# HILP Client API, version 2027-01

This is the interface between an app and an Inbox server. It is complete enough to write an
app from, without reading the server. The reference client is a **PWA** served by the same
server at `/app/` (a choice: no app store review); native apps use the
same API with the alternatives marked *native*. Conventions (version header, ids, times, errors) are in
[`README.md`](README.md).

An app does seven things: find the server, sign the person in, register the device's signing
key (a passkey in the PWA), sync the inbox, answer, sign approvals, and register for push. It holds no state that matters:
everything can be rebuilt from a sync.

## 1. Find the server

The person types their address, such as `sam@fernhill.example`.

1. Take the domain after `@` and fetch `https://<domain>/.well-known/hilp`.
2. If the answer's `hilp.server` names another origin (the domain delegates to a server
   elsewhere, as Matrix does), fetch `<server>/.well-known/hilp` and use that.
3. Check that `hilp.versions` contains `2027-01`; otherwise tell the person the server is
   too old or too new for the app.

A domain that delegates serves a minimal document:

```json
{"hilp": {"server": "https://inbox.fernhill.example"}}
```

The server's own document:

```json
{
  "hilp": {
    "versions": ["2027-01"],
    "server": "https://inbox.fernhill.example",
    "client_api": "https://inbox.fernhill.example/client/v1",
    "agent_api": "https://inbox.fernhill.example/agent/v1",
    "authorization_server": "https://inbox.fernhill.example",
    "kinds": ["question", "approval", "request", "notice", "alert"],
    "answer_types": ["confirm", "choice", "multi", "text", "number", "amount", "date", "form", "none", "done"],
    "assurance": ["A1", "A2"],
    "signature_algs": ["ES256"],
    "features": ["sync", "long-poll", "passkeys", "device-keys", "web-push", "standing-rules", "dedupe", "follow-ups", "unifiedpush"],
    "web_push": {"vapid_public_key": "<base64url, 65-byte uncompressed P-256 point>"},
    "webauthn": {"rp_id": "inbox.fernhill.example", "origin": "https://inbox.fernhill.example"},
    "pwa": {"url": "https://inbox.fernhill.example/app/", "client_id": "https://inbox.fernhill.example/app/client.json"},
    "extensions": []
  }
}
```

Then read `<authorization_server>/.well-known/oauth-authorization-server` (RFC 8414) for the
`authorization_endpoint`, `token_endpoint` and `revocation_endpoint`. Never hard-code paths.

## 2. Sign in (OAuth 2.1, authorization code with PKCE)

The app is a public client: it has no secret. It is identified by a **client id that is a
URL** to its own public metadata document (Client ID Metadata Documents, as MCP adopted),
so no app has to be registered with any server in advance.

### The app's metadata document

**The PWA's** is served by the server itself at `<server>/app/client.json` (discovery,
`pwa.client_id`), so it always names this host:

```json
{
  "client_id": "https://inbox.fernhill.example/app/client.json",
  "client_name": "HILP",
  "client_uri": "https://inbox.fernhill.example/app/",
  "redirect_uris": ["https://inbox.fernhill.example/app/callback"]
}
```

Any other app publishes its own over HTTPS at the URL that is its client id. `client_id`
MUST equal the URL it is served from, and `redirect_uris` MUST list every redirect URI the
app uses. *Native:* a private-use URI scheme the app owns (RFC 8252), or an `https`
universal link. Servers fetch the document when the person signs in and
cache it for up to 10 minutes; they refuse redirects and private addresses, and a client id
longer than 512 characters.

### The flow

1. Make a PKCE `code_verifier`: 43 to 128 characters from `[A-Za-z0-9-._~]` (32 random
   bytes, base64url, give 43). `code_challenge` = base64url(SHA-256(verifier)), no padding.
2. Navigate to the authorization endpoint (the PWA: the same window, `location.assign`, so
   an installed PWA stays in its own window; *native:* `ASWebAuthenticationSession` or
   Custom Tabs):

   ```
   GET <authorization_endpoint>?response_type=code
       &client_id=<metadata URL>
       &redirect_uri=https://inbox.fernhill.example/app/callback
       &code_challenge=<challenge>&code_challenge_method=S256
       &state=<random>&scope=hilp
       &login_hint=<address>            (optional: fills in the address)
   ```

   The server shows its own sign-in page: the app's name and client id, the address, the
   password, and an authenticator code if the person set one up. The device is named after
   its kind ("iPhone", "Mac"), else after the app; `PATCH /client/v1/devices/{id}` renames it.
3. The browser is sent to the redirect URI with `code`, `state` and `iss`. Check that
   `state` is yours and that `iss` equals the authorization server (RFC 9207). On
   `error=access_denied` the person cancelled.
4. Exchange the code within 2 minutes:

   ```
   POST <token_endpoint>
   Content-Type: application/x-www-form-urlencoded

   grant_type=authorization_code&code=<code>&redirect_uri=<same>&client_id=<metadata URL>&code_verifier=<verifier>
   ```

   ```json
   {
     "access_token": "hat_…", "token_type": "Bearer", "expires_in": 3600,
     "refresh_token": "hrt_…", "scope": "hilp",
     "device_id": "dev_3f2a…", "principal": "sam@fernhill.example"
   }
   ```

Each sign-in creates a **device**. Keep `device_id`; it names this installation from now on.
The PWA keeps the verifier and state in `sessionStorage` across the redirect, and the
tokens in IndexedDB (same origin only; the service worker reads them there to fetch).
*Native:* the Keychain or the Android Keystore-backed encrypted storage.

### Sign in with a passkey (the PWA)

An account whose passkey is already active needs no address or password: the passkey says who
the person is, and its user verification that they are there. Passkeys are bound to the
server's origin, so only the server's own app can do this; every other app uses the flow
above. A server that offers it names `hilp_passkey_options_endpoint` in its authorization
server metadata.

1. `POST <hilp_passkey_options_endpoint>` (no body, no token) →
   `{"publicKey": {"challenge", "rpId", "allowCredentials": [], "userVerification": "required", "timeout"}}`.
   The challenge lasts 5 minutes and signs in once.
2. `navigator.credentials.get({publicKey})`, with the challenge decoded to bytes. Fetch the
   options before the tap: Safari wants the call to start from the tap itself.
3. Exchange the assertion for tokens:

   ```
   POST <token_endpoint>
   grant_type=urn:hilp:params:oauth:grant-type:passkey&client_id=<the PWA's client id>
     &assertion=<JSON: {"type", "credential_id", "client_data_json", "authenticator_data", "signature"}>
     &device_id=<this installation's earlier device, optional>
   ```

   The answer is the one above. The device is `verified` at once. With the `device_id` of a
   device of the same person and app that isn't revoked, the app carries on as that device
   (its earlier tokens end); otherwise a new device is created. `invalid_grant` means the
   passkey isn't active here (or the challenge is old or used): offer the password.

### Tokens

- Send `Authorization: Bearer <access_token>` and `HILP-Version: 2027-01` on every Client API
  call. Access tokens last one hour.
- Refresh before or when a call returns `401`:

  ```
  POST <token_endpoint>
  grant_type=refresh_token&refresh_token=<refresh>&client_id=<metadata URL>
  ```

  The answer has the same shape, with a **new refresh token**: replace both. Refresh tokens
  rotate on every use and last 90 days. A refresh token used twice is treated as stolen: the
  server signs the device out (every token is deleted) and the person must sign in again.
  So serialize refreshes in the app (one in flight at a time, across tabs and the service
  worker: the PWA uses a Web Lock, `navigator.locks.request("hilp-refresh", …)`).
- To sign out, `DELETE /client/v1/devices/{own device_id}`; to drop only the tokens,
  `POST <revocation_endpoint>` with `token=<either token>` (RFC 7009).

## 3. Register the device's signing key

Every device has a signing key that needs the person's biometrics (or device PIN) for every
signature. It proves who answered an approval (assurance A2), and it is how a new device is
vouched for. The PWA uses a **passkey** (3a); a native app may instead use a **device key**
in secure hardware (3b). Until a device has one and is verified, it can only call
`GET /client/v1/me`, register its key, verify itself and sign itself out; everything else
answers `403 device_unverified`.

### 3a. A passkey (the PWA)

1. Get the creation options:

   ```
   POST /client/v1/webauthn/register/options
   {}
   ```

   ```json
   {"publicKey": {
     "challenge": "<base64url>", "rp": {"id": "inbox.fernhill.example", "name": "HILP"},
     "user": {"id": "<base64url>", "name": "sam@fernhill.example", "displayName": "Sam Rivera"},
     "pubKeyCredParams": [{"type": "public-key", "alg": -7}],
     "authenticatorSelection": {"residentKey": "required", "requireResidentKey": true, "userVerification": "required"},
     "attestation": "none", "excludeCredentials": [{"type": "public-key", "id": "<credential id>"}],
     "timeout": 300000}}
   ```

   This is `PublicKeyCredentialCreationOptionsJSON`: pass it to
   `PublicKeyCredential.parseCreationOptionsFromJSON` (or decode the base64url fields
   yourself) and call `navigator.credentials.create({publicKey})`. Only ES256 is offered.
   The challenge is valid for this device for 5 minutes.
2. Send the result, `credential.toJSON()` (`RegistrationResponseJSON`: `id`, `rawId`,
   `type`, `response.clientDataJSON`, `response.attestationObject`, all base64url), with an
   optional name for the passkey:

   ```
   POST /client/v1/webauthn/register
   {"credential": {"id": "…", "rawId": "…", "type": "public-key",
                   "response": {"clientDataJSON": "…", "attestationObject": "…"}}, "name": "Jon's iPhone"}
   ```

   The server checks the challenge, that `clientDataJSON.origin` is the server's own origin
   (discovery, `webauthn.origin`), the `rp.id` hash, and that user presence and user
   verification were both performed. Attestation is not checked. Errors:
   `422 bad_challenge`, `422 bad_credential`, `409 key_exists`, `403 proof_required`,
   `422 bad_signature`.

The answer is the device (section 8), with its `passkey`:

- the principal's **first** device becomes `verified` and the passkey `active`;
- from a device that is already verified, the request MUST also carry a proof by an existing
  credential, and the passkey is then `active` at once. The proof is a passkey assertion by
  one of the principal's active passkeys (`"proof": {"type": "webauthn", …}` as in
  `verify-self`, challenge = base64url(SHA-256(payload))), or a native app's device-key
  signature (`"signature"`, as in device verification below), over the RFC 8785 canonical
  JSON of
  `{"device":"<this device id>","hilp":"2027-01","key_id":"<the new passkey's RFC 7638 thumbprint>","principal":"sam@fernhill.example","purpose":"hilp.passkey.add"}`.
  Without one: `403 proof_required`. (A bearer token alone must never mint a key that signs
  approvals.)
- otherwise the device becomes `pending` and the passkey `pending`, until the device is
  verified (below).

**A device that already holds an active passkey** (synced through iCloud Keychain or Google
Password Manager) verifies itself without another device: call
`navigator.credentials.get({publicKey: {challenge, rpId, userVerification: "required"}})`
with challenge = base64url(SHA-256(the **self-verify payload**)), the RFC 8785 canonical JSON
of

```json
{"device":"<this device id>","hilp":"2027-01","principal":"sam@fernhill.example","purpose":"hilp.device.self-verify"}
```

and send

```
POST /client/v1/device/verify-self
{"proof": {"type": "webauthn", "credential_id": "<id>", "client_data_json": "<base64url>",
           "authenticator_data": "<base64url>", "signature": "<base64url DER>"}}
```

The answer is the device, now `verified`. (The same assertion can't verify another device:
the payload names this one.) Try this first when signing in on a new device; only if the
person has no synced passkey, register a new one and have it approved.

### 3b. A device key (native apps)

An ECDSA P-256 key made in secure hardware that needs the person's biometrics for every
signature.

- **iOS:** `SecKeyCreateRandomKey` with `kSecAttrKeyTypeECSECPrimeRandom`, 256 bits,
  `kSecAttrTokenIDSecureEnclave`, and `SecAccessControlCreateWithFlags(…,
  kSecAttrAccessibleWhenUnlockedThisDeviceOnly, [.privateKeyUsage, .biometryCurrentSet], …)`.
  Sign with `SecKeyCreateSignature(key, .ecdsaSignatureMessageX962SHA256, payload)` (it
  hashes the payload itself and returns DER). Use an `LAContext` with a
  `localizedReason` that names what is being signed.
- **Android:** `KeyPairGenerator` for `EC` / `secp256r1` in `AndroidKeyStore`, with
  `setUserAuthenticationRequired(true)`, `setUserAuthenticationParameters(0,
  AUTH_BIOMETRIC_STRONG)`, `setIsStrongBoxBacked(true)` where available; sign with
  `SHA256withECDSA` (DER) through a `BiometricPrompt` `CryptoObject`.

Export the public key as a JWK: `{"kty": "EC", "crv": "P-256", "x": <32 bytes base64url>,
"y": <32 bytes base64url>}` (on iOS, `SecKeyCopyExternalRepresentation` gives
`04 || X || Y`). Its **key id** is the RFC 7638 thumbprint: base64url(SHA-256(the UTF-8 bytes
of `{"crv":"P-256","kty":"EC","x":"<x>","y":"<y>"}`)), exactly those members in that order.

Prove you hold it by signing the **enroll payload**, then register it:

```
PUT /client/v1/device/key
{"jwk": {"kty":"EC","crv":"P-256","x":"…","y":"…"}, "signature": "<base64url DER or r||s>"}
```

The enroll payload is the RFC 8785 canonical JSON (keys sorted, no whitespace) of:

```json
{"device":"dev_3f2a…","hilp":"2027-01","key_id":"<thumbprint>","principal":"sam@fernhill.example","purpose":"hilp.device.enroll"}
```

The answer is the device (section 8). Its `status` is:

- `verified` if this is the principal's first device (trusted on first use), or
- `pending` otherwise. A pending device can only call `GET /client/v1/me`, enroll its key and
  sign itself out; everything else answers `403 device_unverified`. Show the person the key
  id's first 8 characters and ask them to approve this device from one they already use
  (below), or to ask the server's operator (`hilpd device verify <id>`).

### Verifying a new device from an existing one

This applies to both kinds of key. A verified device sees the pending device in its sync
(`devices`). Show both screens the first 8 characters of the pending device's key id (its
`key_id`, or for a passkey its `passkey.key_id`, the RFC 7638 thumbprint of the passkey's
public key). After the person confirms that they match, sign the **verify payload**:

```json
{"device":"<pending device id>","hilp":"2027-01","key_id":"<pending device's key id or passkey key id>","principal":"sam@fernhill.example","purpose":"hilp.device.verify"}
```

and send it, with a passkey assertion (challenge = base64url(SHA-256(payload)), as in 3a) or
a device-key signature:

```
POST /client/v1/devices/{pending device id}/verify
{"proof": {"type": "webauthn", "credential_id": "…", "client_data_json": "…", "authenticator_data": "…", "signature": "…"}}
{"signature": "<device-key signature>"}                     (native)
```

The pending device and its pending passkeys become verified and active (`204`). The
operator can do the same with `hilpd device verify <id>` after checking the key id with the
person.

A device has one device key for life; a new phone, or a reset key, signs in again as a new
device. Passkeys are listed and revoked in section 8.

## 4. Sync

```
GET /client/v1/sync?since=<cursor>&timeout=<seconds>
```

- **First sync** (no `since`): every open Ask, Asks closed in the last 7 days, and the
  `settings`, `devices`, `agents` and `policies`.
- **Later syncs** (`since` = the last `cursor`): only what changed. Each changed Ask comes as
  its whole current form (an **Ask view**, below), so the app replaces its copy by `id`.
  `settings`, `devices`, `agents` and `policies` appear only when they changed, each as the
  complete current list.
- `timeout` (0 to 60, default 0) long-polls: the server answers as soon as something changes,
  or after `timeout` seconds with nothing new. Use 30 while the app is in the foreground.
- `more: true` means there is more to fetch: call again at once with the new cursor.
- `counts.open` is the number of Asks waiting for the person (`delivered`, `seen`,
  `input_required`): use it for the badge.

```json
{
  "cursor": "1842",
  "more": false,
  "counts": {"open": 2},
  "asks": [ <Ask view>, … ],
  "settings": { … },
  "devices": [ … ],
  "agents": [ … ],
  "policies": [ … ]
}
```

Sync when the app opens, when a push arrives, while in the foreground (long-poll), and in a
background refresh. Asks in `submitted` or `held` are never sent: a question asked at 03:00
under quiet hours appears at 07:00.

**Offline alert.** If the app has not completed a sync for `settings.offline_alert_hours`
(default 6), it raises a local notification on the phone ("Your HILP server has not answered
since 04:10"). With no other channel, this is how a dead server is noticed.

History beyond the first sync: `GET /client/v1/asks?state=open|closed|all&topic=<t>&before=<b>&limit=<n>`
returns `{"asks": [...], "before": "<b>"}`, newest first; pass `before` back for the next
page. `GET /client/v1/asks/{id}` returns one Ask view with its `log`.

## 5. The Ask view

What an app renders. Fields an agent submitted, plus what the server knows:

```json
{
  "hilp": "2027-01",
  "id": "01JF3Q8Z5W7G2K4M9P6R1T3V5X",
  "agent": "otto.accounting@fernhill.example",
  "agent_info": {"id": "otto.accounting@fernhill.example", "name": "Otto (accounting)", "operator": "fernhill.example"},
  "principal": "sam@fernhill.example",
  "topic": "accounting/audit",
  "kind": "approval",
  "mode": "live",
  "title": "Book the Fernhill year-end close for FY2026?",
  "detail": "Longer plain text, optional.",
  "facts": [
    {"text": "14 closing entries; profit before tax R 1 204 300 to R 1 187 950", "source": "ERPNext PCV draft", "at": "2026-12-08T03:41:00+02:00"},
    {"text": "The accountant wrote:", "quote": "Please book it before Friday", "untrusted": true, "source": "email, 7 Dec"}
  ],
  "recommendation": {"option": "approve", "reason": "Matches the audit report; no VAT effect"},
  "answer": {"type": "choice", "options": [
    {"id": "approve", "label": "Approve"},
    {"id": "change", "label": "Change", "text": "required"},
    {"id": "accountant", "label": "Ask the accountant"}
  ]},
  "action": {"type": "erpnext.period-close", "params": {"company": "Fernhill", "year": "FY2026", "net": "-16350.00 ZAR"}, "digest": "sha-256=…"},
  "assurance": "A2",
  "urgency": "normal",
  "not_before": "2026-12-08T07:00:00+02:00",
  "expires": "2026-12-08T23:59:59+02:00",
  "state": "delivered",
  "responses": [],
  "reminders": 0,
  "also_for": [{"id": "otto.property@fernhill.example", "name": "Otto (property)", "operator": "fernhill.example"}],
  "created": "2026-12-08T01:41:02.000000Z",
  "updated": "2026-12-08T05:00:00.000000Z",
  "version": "1840"
}
```

`follow_up`, `resolution`, `withdrawal`, `also_for`, `detail`, `facts`, `not_before` and
`action` are absent when they have no value.

| Field | How to show it |
| --- | --- |
| `agent_info` | Who is asking. The server authenticated the agent, so this is verified: show the name and the operator (domain). |
| `also_for` | Other agents that asked the same thing (deduplicated into this one card). One answer goes to all of them. |
| `kind` | `question`, `approval`, `request` (something only the person can do; the agent closes it when it sees it done), `notice` (for information, perhaps with options such as undo), `alert` (something went wrong). |
| `mode` | `test` replaces `[DRY RUN]`: show a clear TEST badge. An answer to a test Ask can never authorize a live action. |
| `title`, `detail` | Plain text, not Markdown. `detail` may be long (a report): show it collapsed. |
| `facts` | Each with its `source` and `at`. A fact with `quote` is a third party's own words and `untrusted: true`: render it visibly as a quotation, never as the agent's words, and never make links in it tappable without showing the full URL. `sensitive: true` facts are hidden on the lock screen and in previews. |
| `recommendation` | Always present on questions and approvals. Show it first, with its `reason`, so "OK" (accept the recommendation) is one tap. It names an `option` (choice) or a `value` (other types). |
| `answer` | What kind of answer is wanted: section 6. |
| `action`, `assurance` | On approvals: describe the action in words generated from `action.type` and `action.params` (show every param; do not trust `title` alone), and require a device signature when `assurance` is `A2`. |
| `urgency` | `low`, `normal`, `critical`. Sort by urgency, then `expires`. |
| `expires` | Show a countdown when it is near. After it, no answer is accepted. |
| `state` | See the README. `answered` Asks show "waiting for the agent"; `resolved` ones show the `resolution`. |
| `follow_up` | When `state` is `input_required`, the agent asked something more on the same card: render `follow_up.title`, `facts`, `answer` and `recommendation` in place of the original's, with the original above for context. |
| `responses` | Every answer so far, including from the person's other devices. |
| `resolution` | `{"result": "done"|"not_done"|"partly_done", "text": "what was done", "response": "<response id>"}`. |
| `withdrawal` | `{"reason", "superseded_by"}`: the agent no longer needs an answer. |

**Unknown kinds and answer types.** An app that meets a `kind` or `answer.type` it does not
know MUST still show `title`, `detail` and `facts`, and offer a free-text answer
(`{"text": …}`), never nothing.

Tell the server when the person opens an Ask: `POST /client/v1/asks/{id}/seen` (moves
`delivered` to `seen`; harmless to repeat).

## 6. Answer

```
PUT /client/v1/asks/{id}/responses/{response id}
{
  "outcome": "answered",
  "value": {"option": "change", "text": "Book it in FY2027 instead"},
  "at": "2026-12-08T07:12:44Z",
  "follow_up": null,
  "standing_rule": null,
  "proof": null
}
```

- The app makes the response id (a new ULID) **when the person taps**, and keeps the request
  in an outbox until the server answers. `PUT` is idempotent: an answer given on a plane is
  sent once when the connection returns, however many times it is retried. Keep the body
  byte-for-byte the same across retries (same `at`).
- `at` is when the person answered, in UTC, **whole seconds** (`2026-12-08T07:12:44Z`).
- `201` returns the updated Ask view (`state: answered`). `200` means this response was
  already recorded. `409 already_answered` means another device answered first: sync and
  show that answer. `409 expired` / `not_answerable`: the Ask can no longer be answered.
- When `state` is `input_required`, set `follow_up` to `follow_up.id` and answer the
  follow-up's `answer`.

### Outcomes

| `outcome` | `value` |
| --- | --- |
| `answered` | The answer, by type (below) |
| `declined` | `null`, or `{"text": "why"}`: the person will not answer |
| `deferred` | `{"until": "<time in the future>", "text": "optional"}`: ask me later |
| `question` | `{"text": "How long would it be down?"}`: the person asks back; the agent may reply with a follow-up |

### Values by answer type

| `answer.type` | Spec fields | `value` |
| --- | --- | --- |
| `confirm` | | `{"confirm": true}` or `false` |
| `choice` | `options[]`: `id`, `label`, `description`, `text` (`required`/`optional`) | `{"option": "<id>"}`; `text: required` on the option means the note must be non-empty |
| `multi` | `options[]` as above | `{"options": ["<id>", …]}`; the note is required if a chosen option has `text: required` |
| `text` | `placeholder` | `{"text": "…"}`, 1 to 4000 characters (the answer is the text) |
| `number` | `min`, `max` | `{"number": 42.5}` |
| `amount` | `currency` (ISO 4217) | `{"amount": "1250.00", "currency": "ZAR"}` (decimal string, up to 4 decimals) |
| `date` | | `{"date": "2026-12-31"}` |
| `form` | `schema`: MCP's flat elicitation schema (`type: object`, `properties` of `string`/`number`/`integer`/`boolean` with `title`, `description`, `enum`, `enumNames`, `minLength`, `maxLength`, `minimum`, `maximum`, `format`, `default`; `required`) | `{"fields": {"<name>": <value>, …}}` |
| `none` (notices, alerts) | | `null` or `{"text": "…"}`: an acknowledgement |
| `done` (requests) | | `{"done": true}`. The agent still checks for itself before it resolves |
| unknown | | `{"text": "…"}` |

**The person's own answer.** Whatever the type, `value` may instead be `{"text": "…"}` alone
(1 to 4000 characters, outcome `answered`): the person's own answer, in their own words, in
place of the answers the agent offered, for when none of them says what the answer should
be (owner, 2026-12-10). Apps offer it beside the set answers ("Something else" on a choice,
"Type your own answer" on the others); a `text` answer and the unknown-type fallback already
have this shape. On an A2 Ask it is signed like any answer, but it never matches an approving
option, so it can never authorize the action.

**Every answer may carry a note.** Whatever the type, `value` may add `"text"`, up to 4000
characters: the person's own words beside the answer ("Approve, but pay it from the Capitec
account"; "R 18 500, excluding VAT"). Answers are often nuanced, so apps offer a note box on
every answer, and on declining (`declined`, `{"text": "why"}`) and putting off (`deferred`,
`{"until": …, "text": …}`) too. An option's `text: optional` is now the default and changes
nothing; `text: required` still makes the note mandatory for that option. The note is part
of `value`, so on A2 approvals it is signed with the answer. **Agents must read the note**:
it can qualify, limit or add a condition to the answer, and where it does, the note wins over
the bare answer; if the two can't both be honoured, ask back with a `follow_up` rather than
act.

### Standing rules

Any response may carry `"standing_rule": {"text": "Always restart it above 90%"}` (and
optionally `"topic"`, defaulting to the Ask's, in the same form as an Ask's topic, else
`422 invalid`): "and from now on, do this". A rule's topic covers itself and the topics below
it, matched literally. The server keeps
it as a policy that the agent reads before asking again. The person sees and revokes them
in `policies` (section 8).

## 7. Sign approvals (assurance A2)

An Ask with `assurance: "A2"` (approvals that move money, touch security, or cannot be
undone) accepts `outcome: answered` only with a **proof**: a passkey assertion (or a
native device-key signature) over the response, made after biometrics. Other outcomes (decline, defer, ask back) need no
proof, but may carry one.

1. Show the action in words from `action.params`, and the value being given.
2. Build the **response payload**: the RFC 8785 canonical JSON of

   ```json
   {
     "action_digest": "<ask.action.digest, or null>",
     "agent": "<ask.agent>",
     "ask": "<ask.id>",
     "at": "<the response's at, UTC, whole seconds, ending in Z>",
     "follow_up": "<follow-up id, or null>",
     "hilp": "2027-01",
     "mode": "<ask.mode>",
     "outcome": "answered",
     "principal": "<the principal's address>",
     "purpose": "hilp.response",
     "response": "<the response id>",
     "standing_rule": <the standing_rule object, or null>,
     "value": <the value object, or null>
   }
   ```

   RFC 8785 means: members sorted by key (as above), no whitespace, strings escaped minimally,
   numbers in ECMAScript form. Omit an empty `topic` from `standing_rule`.
3. **The PWA:** call `navigator.credentials.get({publicKey: {challenge, rpId:
   <webauthn.rp_id>, userVerification: "required", allowCredentials: [{type: "public-key",
   id: <this device's passkey.credential_id>}]}})` with challenge =
   base64url(SHA-256(payload bytes)), no padding. The assertion signs
   `authenticatorData || SHA-256(clientDataJSON)`, and `clientDataJSON` holds the challenge,
   so it signs this exact payload. Show the action in words on the screen before asking:
   the browser's passkey prompt can't show it. Send:

   ```json
   "proof": {"type": "webauthn", "credential_id": "<rawId, base64url>", "client_data_json": "<base64url>",
             "authenticator_data": "<base64url>", "signature": "<base64url DER>"}
   ```

   *Native:* sign the payload bytes with the device key (ES256: ECDSA P-256 over SHA-256;
   DER, or the 64-byte `r||s` form), base64url without padding, with a biometric prompt
   whose reason names the action ("Approve: book the Fernhill year-end close"), and send
   `"proof": {"type": "device-key", "key_id": "<this device's key id>", "signature": "<base64url>"}`.

The server checks a `webauthn` proof against the principal's active passkeys (origin,
`rp.id` hash, user presence and verification, a sign counter that only rises, and the
challenge), a `device-key` proof against the key enrolled for this device, records the
response with `assurance: "A2"`, and refuses an unsigned answer with
`422 assurance_required` and a wrong one with `422 bad_signature`. The agent, or the system
that carries out the action, can check the same signature itself with the keys the server
publishes (Agent API), so neither has to trust the server's word. Because the payload binds
the action digest, the value, the mode and the response id, a signature cannot be replayed
for another action, another answer or a test Ask.

A worked example with real bytes is produced by `go test ./internal/model -run Example -v`.

## 8. Devices, settings, agents, policies

**Who am I.** `GET /client/v1/me` →
`{"principal": {"id", "name"}, "device": {"id", "name", "status", "key_id", "client_id", "passkey"}, "server": {"url", "version"}}`.

**Devices.** `GET /client/v1/devices` → `{"devices": [device]}`:

```json
{"id": "dev_3f2a…", "name": "Jon's iPhone", "client_id": "https://…/app/client.json", "client_name": "HILP",
 "status": "verified", "key_id": null, "jwk": null,
 "passkey": {"credential_id": "…", "key_id": "Yk3f…", "status": "active"},
 "created": "…", "verified": "…", "verified_by": "first-device", "revoked": null, "last_seen": "…", "current": true}
```

`key_id` and `jwk` are a native app's device key (null in the PWA); `passkey` is the newest
passkey registered from the device that isn't revoked, or null.

`status` is `new` (signed in, no key yet), `pending` (key enrolled, waiting for
verification), `verified` or `revoked`. `PATCH /client/v1/devices/{id}` with `{"name": "…"}`
renames. `DELETE /client/v1/devices/{id}` revokes: any device may revoke itself; a verified
device may revoke any other (a lost phone). A revoked device's tokens and pushers are
deleted, and its key and the passkeys registered from it can no longer sign (even where a
passkey has synced to another device: that device registers its own). A device signing itself
out adds `?keep_passkeys=true`, which leaves its active passkeys working, so the person can
sign in again with one; it is ignored when revoking another device.

**Passkeys.** `GET /client/v1/passkeys` →
`{"passkeys": [{"credential_id", "device", "name", "key_id", "status", "created", "activated", "revoked"}]}`
(`status` is `pending`, `active` or `revoked`). `DELETE /client/v1/passkeys/{credential id}`
revokes one.

**Settings** (the person's delivery policy, enforced by the server):
`GET /client/v1/settings`, `PUT /client/v1/settings` with the whole object:

```json
{
  "timezone": "Africa/Johannesburg",
  "quiet_hours": {"start": "23:00", "end": "07:00"},
  "breakthrough": ["critical"],
  "reminder_hours": 24,
  "escalate_after": 5,
  "lock_screen": "title",
  "offline_alert_hours": 6
}
```

| Setting | Effect |
| --- | --- |
| `timezone`, `quiet_hours` | No Ask is released or pushed in quiet hours (`null` for none), unless its urgency is listed in `breakthrough` |
| `reminder_hours` | An unanswered Ask is pushed again this often (outside quiet hours) |
| `escalate_after` | After this many reminders, a `low` Ask is raised to `normal` |
| `lock_screen` | `title` (the default): Web Push carries the agent's name, the Ask's kind and its title, unless the Ask is private (section 9); `generic`: notifications say only "Something is waiting" |
| `offline_alert_hours` | Section 4 |

**Agents** the person has allowed: `GET /client/v1/agents` →
`{"agents": [{"agent": {"id", "name", "operator"}, "allowed": true, "enabled": true}]}`.
`PATCH /client/v1/agents/{agent id}` with `{"allowed": false}` stops an agent from asking.
There is no limit on how many Asks an agent may send: the person controls an agent by
allowing or stopping it. (Adding an agent is the operator's job:
`hilpd agent add`.)

**Policies** (standing rules): `GET /client/v1/policies` →
`{"policies": [{"id": "pol_…", "agent", "topic", "text", "response", "created"}]}`;
`DELETE /client/v1/policies/{id}` revokes one.

## 9. Push

The server never sends the content of an Ask through a push service in the clear. A push is
a wake-up (the Ask id, the urgency and the open count) and, for Web Push with
`lock_screen: "title"`, a preview of who is asking and what, encrypted to the browser; the
app fetches the Ask itself over TLS.

### Web Push (the PWA)

1. Register the service worker (`/app/sw.js`, scope `/app/`). On iOS, Web Push works only
   once the PWA is added to the Home Screen (iOS 16.4 and later): show that step first.
2. On a tap by the person (browsers require a gesture), ask
   `Notification.requestPermission()`, then subscribe with the server's VAPID key (discovery,
   `web_push.vapid_public_key`, or `GET /client/v1/push/vapid` → `{"public_key"}`):
   `registration.pushManager.subscribe({userVisibleOnly: true, applicationServerKey: <the
   key, decoded from base64url>})`.
3. Register the subscription, `subscription.toJSON()`:

   ```
   PUT /client/v1/pushers
   {"kind": "webpush", "url": "<subscription.endpoint>", "keys": {"p256dh": "…", "auth": "…"}}
   ```

   `app_id` defaults to `hilp-pwa`; the endpoint is the `pushkey`. Register again on every
   start (the endpoint can change), and in the service worker's `pushsubscriptionchange`.

The server encrypts each message for the subscription (RFC 8291, `aes128gcm`) and signs a
VAPID header (RFC 8292, `sub` = the server's URL), with `Urgency` `low`, `normal` or `high`
(for `critical`) and a TTL. It drops a subscription the push service answers `404` or `410`
for. The service worker receives this JSON as `event.data.json()`:

```json
{"event": "ask", "ask": "01JF3Q…", "urgency": "normal", "counts": {"open": 2},
 "server": "https://inbox.fernhill.example", "agent": "Otto (accounting)", "kind": "question",
 "title": "Close the Fernhill books for November?"}
```

`event` is `ask` (new, or released after quiet hours), `reminder`, or `closed`: the Ask was
withdrawn by its agent or expired, so replace its notification and update the badge: show
one under the Ask's `tag`, silently, saying it is no longer needed, and **leave it showing**.
A push whose notification is closed before the push event ends counts as silent, and after a
few of those Safari revokes the subscription without telling the app, the server or the push
service (which goes on accepting pushes for it). The app closes these replacements when it is
next opened. A `closed` push carries `agent` and `title` under the same rules as an `ask`
push. The server sends `closed` only for an Ask it had released to the apps. On every launch
the app re-registers its subscription; when notifications are allowed but the browser has no
subscription, it subscribes again, or (where that needs a user gesture, as on iOS) tells the
person that notifications stopped and offers to turn them back on. `agent` (the agent's
display name) and `kind` are present when `settings.lock_screen` is `title`; `title` (the
Ask's, or its follow-up's) too, unless the Ask is **private**: it has a `sensitive` fact, an
`action`, or requires assurance `A2`, whose titles tend to name amounts and accounts. Show
the agent as the notification's title and the Ask's title as its body, or a phrase for the
kind ("Needs your approval") when there is none; without `agent`, show "Something is
waiting for you". The payload is encrypted to the browser (RFC 8291), so the push service
(Apple, Google, Mozilla) sees only its size and timing; the preview limits are for the lock
screen. Every push MUST show a notification (iOS and Chrome revoke
the subscription otherwise), so the server sends no silent `sync` pushes to browsers: the
PWA syncs when it is opened or focused. Set the badge with `navigator.setAppBadge(open)`.
Use the Ask id as the notification `tag`, so a reminder replaces the first; on
`notificationclick`, open or focus `/app/` at the Ask.

### Native apps and UnifiedPush

```
PUT /client/v1/pushers
{"kind": "gateway", "app_id": "com.example.hilp.ios", "pushkey": "<APNs or FCM token>",
 "url": "https://push.example.com/_hilp/push/v1/notify", "data": {}}
{"kind": "unifiedpush", "app_id": "com.example.hilp", "url": "<UnifiedPush endpoint>"}
```

- `gateway`: the app's publisher's push gateway ([`push-gateway.md`](push-gateway.md)),
  which holds the APNs or FCM credentials and receives `sync` events too. The reference
  stack runs none: it is for other publishers' native apps.
- `unifiedpush`: the server posts `{"event", "ask", "urgency", "counts": {"open": n},
  "server"}` to the endpoint as it is.

One pusher per device and `app_id`: a new endpoint or token replaces the old.
`GET /client/v1/pushers` lists them; `DELETE /client/v1/pushers/{id}` removes one.

**Answering from the notification.** Simple choices (`confirm`, `choice` without required
text, `none`, `done`) may be offered as notification actions; the service worker (or app)
sends the same `PUT` as the app. Approvals (`A2`) always open the app for the passkey.

## 10. Conformance

An app may call itself a HILP client at one of two levels.

**Basic.** Discovery and delegation; sign-in with PKCE and a metadata document; token
refresh with rotation; device key enrollment; sync with cursor and long-poll; rendering of
questions (`confirm`, `choice`, `text`), notices and alerts, with the verified agent and
operator, facts with sources, quoted untrusted text shown as quoted, the recommendation, the
TEST badge, and the fallback for unknown kinds and types; idempotent answers with an
offline outbox; `seen`; push registration; the offline alert (in the PWA, when opened).

**Full.** Basic, plus every answer type including forms; requests; follow-ups and asking
back; A2 approvals signed with a passkey or device key; standing rules; device verification and
revocation; settings, agents and policies.

The reference server's test suite (`go test ./internal/server`) drives every call above from
a simulated app, and is the conformance test for servers until a separate suite is written.
