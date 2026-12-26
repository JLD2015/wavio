# HILP 2.0 Client API, draft

> Wavio runs this. The version before it is the [2027-01 Client API](../client-api.md).

This is the interface between an app and an Inbox server. The reference client is a web app
(PWA), served by the same server at `/app/`. An app finds the server, signs the person in,
registers a passkey, syncs the inbox, answers, signs approvals, and receives notifications. It
holds nothing that matters: everything can be rebuilt from a sync. Version header, ids, times,
states and errors are in the [overview](README.md).

## 1. Find the server

The person types their address, such as `sam@fernhill.example`.

1. Take the domain after `@` and fetch `https://<domain>/.well-known/hilp`.
2. If the answer's `hilp.server` names another origin (the domain delegates to a server
   elsewhere, as Matrix does), fetch `<server>/.well-known/hilp` and use that.
3. Check that `hilp.versions` contains a version the app speaks; otherwise tell the person the server is
   too old or too new for the app.

A domain that delegates serves a minimal document:

```json
{"hilp": {"server": "https://inbox.fernhill.example"}}
```

The server's own document:

```json
{
  "hilp": {
    "versions": ["2027-01", "2.0-draft"],
    "server": "https://inbox.fernhill.example",
    "client_api": "https://inbox.fernhill.example/client/v1",
    "agent_api": "https://inbox.fernhill.example/agent/v1",
    "authorization_server": "https://inbox.fernhill.example",
    "kinds": ["question", "approval", "request", "notice", "alert", "task"],
    "answer_types": ["choice", "text", "amount", "done", "none"],
    "signature_algs": ["ES256"],
    "features": ["sync", "long-poll", "passkeys", "web-push", "follow-ups", "tasks"],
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
  "client_name": "Inbox",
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

- Send `Authorization: Bearer <access_token>` and `HILP-Version` on every Client API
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

## 3. Register a passkey

A passkey proves who answered an approval, and it is how a new device is vouched for. Until a
device is verified it can only call `GET /client/v1/me`, register its passkey, verify itself and
sign itself out; everything else answers `403 device_unverified`.

1. Get the creation options:

   ```
   POST /client/v1/webauthn/register/options
   {}
   ```

   ```json
   {"publicKey": {
     "challenge": "<base64url>", "rp": {"id": "inbox.fernhill.example", "name": "Inbox"},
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
                   "response": {"clientDataJSON": "…", "attestationObject": "…"}}, "name": "Sam's iPhone"}
   ```

   The server checks the challenge, that `clientDataJSON.origin` is the server's own origin
   (discovery, `webauthn.origin`), the `rp.id` hash, and that user presence and user
   verification were both performed. Attestation is not checked. Errors:
   `422 bad_challenge`, `422 bad_credential`, `409 key_exists`, `403 proof_required`,
   `422 bad_signature`.

The answer is the device (section 9), with its `passkey`:

- the first device of an account that has **never had an active passkey** becomes `verified`, and
  the passkey `active`. For any other account, an
  existing passkey vouches for the device, or the server's operator does;
- from a device that is already verified, the request MUST also carry a `proof` by one of the
  person's active passkeys, as in `verify-self` below, over the RFC 8785 canonical JSON of
  `{"device":"<this device id>","key_id":"<the new passkey's RFC 7638 thumbprint>","principal":"sam@fernhill.example","purpose":"hilp.passkey.add"}`.
  The new passkey is then `active` at once. Without one: `403 proof_required`;
- otherwise the device and its passkey are `pending`, until the device is verified (below).

**A device that already holds an active passkey** (synced through iCloud Keychain or Google
Password Manager) verifies itself without another device: call
`navigator.credentials.get({publicKey: {challenge, rpId, userVerification: "required"}})`
with challenge = base64url(SHA-256(the **self-verify payload**)), the RFC 8785 canonical JSON
of

```json
{"device":"<this device id>","principal":"sam@fernhill.example","purpose":"hilp.device.self-verify"}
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

### Verifying a new device from an existing one

A verified device sees the pending one in its sync (`devices`). Show both screens the first 8
characters of the pending passkey's key id. After the person confirms that they match, sign the
canonical JSON of

```json
{"device":"<pending device id>","key_id":"<pending passkey's key id>","principal":"sam@fernhill.example","purpose":"hilp.device.verify"}
```

with an active passkey, as above, and send it:

```
POST /client/v1/devices/{pending device id}/verify
{"proof": {"type": "webauthn", "credential_id": "…", "client_data_json": "…", "authenticator_data": "…", "signature": "…"}}
```

The pending device and its passkey become verified and active (`204`). The operator can do the
same with `hilpd device verify <id>`, after checking the key id with the person.

## 4. Sync

```
GET /client/v1/sync?since=<cursor>&timeout=<seconds>
```

- **First sync** (no `since`): every open Ask, Asks closed in the last 7 days, and the
  `settings`, `devices` and `agents`.
- **Later syncs** (`since` = the last `cursor`): only what changed. Each changed Ask comes
  whole (an **Ask view**, below), so the app replaces its copy by `id`. The lists appear only
  when they changed, each complete.
- `timeout` (0 to 60) long-polls: the server answers as soon as something changes.
- `more: true` means there is more to fetch: call again with the new cursor.
- `counts.open` is the number of Asks waiting for the person: use it for the badge. It leaves
  out the ones that were put off until later.

```json
{
  "cursor": "1842",
  "more": false,
  "counts": {"open": 2},
  "asks": [],
  "settings": {},
  "devices": [],
  "agents": []
}
```

Sync when the app opens, when a push arrives and while in the foreground. `held` Asks are never
sent: a question asked at 03:00 under quiet hours appears at 07:00.

**Offline alert.** An app that has not completed a sync for 6 hours says so on the phone
("Your Inbox has not answered since 04:10").

History beyond the first sync: `GET /client/v1/asks?state=open|closed|all&topic=<t>&before=<b>&limit=<n>`,
newest first. `GET /client/v1/asks/{id}` returns one Ask view with its `log`.

## 5. The Ask view

What an app renders: the fields the agent sent (Agent API, Ask), plus what the server knows.

```json
{
  "id": "01JF3Q8Z5W7G2K4M9P6R1T3V5X",
  "agent": "otto.finance@fernhill.example",
  "agent_info": {"name": "Otto (finance)", "operator": "fernhill.example"},
  "principal": "sam@fernhill.example",
  "topic": "finance/payments",
  "kind": "approval",
  "mode": "live",
  "title": "Pay Northgrid Energy $18,420.55 for November?",
  "facts": [{"text": "The invoice matches the meter readings", "source": "Invoice INV-2026-11-0931", "at": "2026-12-08T03:41:00Z"}],
  "recommendation": {"outcome": "approved", "reason": "Complete, and due on the 15th"},
  "action": {"type": "bank.payment", "params": {"to": "Northgrid Energy", "amount": "18420.55 USD", "reference": "INV-2026-11-0931"}},
  "urgency": "normal",
  "expires": "2026-12-09T17:00:00Z",
  "revision": 1,
  "state": "delivered",
  "deferred_until": null,
  "shown_at": "2026-12-08T07:00:03Z",
  "used": null,
  "responses": [],
  "created": "2026-12-08T03:41:02Z",
  "version": "1840"
}
```

| Field | How to show it |
| --- | --- |
| `agent_info` | Who is asking. The server authenticated the agent: show the name and the operator |
| `kind` | See the Agent API. A `task` is the person's own (section 8) |
| `mode` | `test` gets a clear TEST badge |
| `title`, `detail` | Plain text. Show a long `detail` collapsed |
| `facts` | Each with its `source` and `at`. A fact with `quote` is a third party's own words: show it as a quotation, never as the agent's, and never make its links tappable without the full address. Hide `sensitive` facts on the lock screen and in previews |
| `recommendation` | Show it first, with its `reason` |
| `action` | Section 7 |
| `if_unanswered` | Show it beside the expiry. On questions and requests without it, and always on approvals, say "If you don't answer, Otto does nothing" |
| `always` | What the person wants to hold from now on, from an answer or a task, until the agent has dealt with it |
| `made_under` | The version the Ask was made under. An approval made under `2027-01` also carries its `answer` and `action.digest`, and is shown, signed and sent as the [2027-01 Client API](../client-api.md), sections 6 and 7, says |
| `deferred_until` | Put off by the person. Show these in their own group, "Later". They can still be answered early |
| `follow_up` | In `input_required`, the agent's further question. Show it in place of the original, with the original above it. On an approval it brings more detail and facts, and the decision stays the same |
| `responses` | Every answer so far, from every device |
| `used` | `{"at", "event"}`: the agent spent the answer. On an approval, only the outcome is still to come |
| `previous` | How the last Ask with this key ended, if there was one |
| `resolution`, `withdrawal` | How it ended, in the agent's words |

An answer that has waited long for its agent is worth a line: show when the agent was last
seen (`agents`, section 9).

**Unknown kinds and answer types.** Show `title`, `detail` and `facts`, and take the person's
own words (`other`). Never show nothing.

`POST /client/v1/asks/{id}/seen` tells the server that the person opened an Ask.

## 6. Answer

```
PUT /client/v1/asks/{id}/responses/{response id}
{
  "outcome": "answered",
  "revision": 1,
  "value": {"option": "yes"},
  "note": "But not before 8",
  "at": "2026-12-08T07:12:44Z"
}
```

| Field | Rules |
| --- | --- |
| `outcome` | `approved`, `answered`, `declined`, `other`, `question` or `deferred` ([overview](README.md)) |
| `revision` | Required: the revision that was on the screen |
| `value` | With `answered` only, and always in the form the Ask's answer type says |
| `note` | The person's own words, up to 4,000 characters. Required with `other` and `question`; allowed with everything except `approved` |
| `until` | With `deferred` only: when to ask again. It must be before `expires` |
| `replaces` | On an approval that already has a response: the id of the latest one (below) |
| `always` | Optional, up to 1,000 characters: what should hold from now on, in the person's own words. With `answered`, `other` or `declined`. On an approval only with `declined`: a lasting "no" is fine, a lasting "yes" is not (`422 invalid`). Never on a `test` Ask (`422 invalid`): the app doesn't offer it there |
| `signed`, `proof` | With `approved` only (section 7) |
| `at` | When the person answered, in UTC, whole seconds |

- The app makes the response id **when the person taps**, and keeps the request in an outbox
  until the server answers. Send the same bytes however often you retry. Until then the card says
  "Not sent yet", never "Approved" or "Declined".
- `201` returns the updated Ask view; `200` means this response was already recorded.
- `409 changed`: the Ask moved on after the person saw it. Keep what they typed, show what
  changed, and let them answer again. `declined`, `question` and `deferred` are accepted at any
  revision: a "no" is never lost to a race.

**The person's own words, always.** Whatever the Ask wants, offer a place to write something
else (`other`), and a note beside every answer.

**On an approval, words withhold the yes.** "Approve, but pay it from the other account" is
not a yes to the action on the screen. So as soon as the person types, the button changes from
Approve to **Send as a change**, with the line "Nothing is approved yet", and the app sends
`other` with the note. The agent comes back with the changed action as a new approval. The
server refuses `approved` with a note.

**Changing an answer.** Until an approval is used, the person can change their mind. A new
response carries `replaces`, the id of the latest one; without it, or if another device
answered in between, the reply is `409 already_answered` and the app shows the current answer.
`declined` needs no `replaces`: it always cancels an approval that was not used yet. "Latest"
means last accepted by the server.

On everything but an approval, the first answer stands until the agent asks a follow-up: another
response, of any outcome, is refused with `409 already_answered`. `question` and `other` count as
answers here; `deferred` doesn't.

**Always.** Beside an answer, the app offers "From now on" and lets the person say what should
hold. The box starts empty: the app never fills it from the Ask. It goes to the agent that asked, which writes it into its own instructions (Agent API,
Answers that should last). The app keeps no list of rules. It shows on the card what became of
the wish:

- "Waiting for Otto to take this on", until the agent resolves the Ask. The wish holds from now, so
  offer "Change or end this" here too;
- "Otto says it will follow this", with the person's words and the words the agent kept
  (`resolution.rule.text`) one above the other, so that a wider rule shows. Offer "Change or end
  this", which starts a task with `always` for the same agent, in this Ask's `topic`;
- "Otto did not take this on", with the reason, when `kept` is `false` or the Ask expired without a
  `rule`. Notify the person of this one (`rule_not_kept`).

That is the agent's own word. The test is whether it asks again. So when a new Ask has a `previous`
with `always`, the app says at the top of the card: "On 8 December you said, from now on: …", with their
words.

**Later.** The Ask stays open, out of the badge count, and comes back as a notification at
`until` (after quiet hours, if that falls inside them). Reminders then carry on as before.
On an approval that has an answer and wasn't used, Later takes that answer back, and the Ask returns
to `seen`.

## 7. Sign an approval

`approved` is accepted only with a passkey signature over everything the person agreed to.

**Before the signature.** The app draws the approve button; its words never come from the
agent. Approve is never preselected. Show every parameter of the action, generated from
`action`, with control and direction characters made visible, inside lists too: the title alone
is the agent's claim. Approve works only once every row of the action has been on the screen.

**What is signed.** The app writes this object as UTF-8 JSON, once:

```json
{
  "format": "hilp-approval-1",
  "ask": "01JF3Q8Z5W7G2K4M9P6R1T3V5X",
  "revision": 1,
  "agent": "otto.finance@fernhill.example",
  "principal": "sam@fernhill.example",
  "mode": "live",
  "expires": "2026-12-09T17:00:00Z",
  "shown": {
    "title": "Pay Northgrid Energy $18,420.55 for November?",
    "detail": null,
    "facts": [{"text": "The invoice matches the meter readings", "source": "Invoice INV-2026-11-0931", "at": "2026-12-08T03:41:00Z"}],
    "recommendation": {"outcome": "approved", "reason": "Complete, and due on the 15th"},
    "follow_up": null
  },
  "action": {"type": "bank.payment", "params": {"to": "Northgrid Energy", "amount": "18420.55 USD", "reference": "INV-2026-11-0931"}},
  "response": "01JF3TB7M2C8D4F6H9J1K3N5P7",
  "outcome": "approved",
  "at": "2026-12-08T10:06:12Z"
}
```

`shown.follow_up` holds the `detail` and `facts` of the latest follow-up, or null. Every member above
is always present. Copy each value as the Ask view gave it; one the Ask view doesn't have is `null`,
never left out or empty. Two values are the same when their RFC 8785 canonical forms are the same,
and the same goes for the `action` in a `use`. A server refuses an Ask whose `action` holds an
integer beyond 2^53 (`422 invalid`): send it as a string. The format
has a name of its own, separate from the version of the protocol, so an old approval can still
be checked after the protocol moves on.

**How.** Those exact bytes are what counts: nobody rebuilds or reformats them. Call
`navigator.credentials.get` with challenge = SHA-256(bytes), the server's `rp_id`,
`userVerification: "required"` and this device's passkey, and send:

```json
{
  "outcome": "approved",
  "revision": 1,
  "at": "2026-12-08T10:06:12Z",
  "signed": "<the bytes, base64url>",
  "proof": {"type": "webauthn", "credential_id": "…", "client_data_json": "…", "authenticator_data": "…", "signature": "…"}
}
```

**How it is checked**, by the server and by anyone else:

1. `client_data_json` has type `webauthn.get`, the server's origin, and base64url(SHA-256(the
   bytes)) as its challenge.
2. `authenticator_data` starts with SHA-256(`rp_id`) and says that the person was present and
   verified.
3. The signature (ES256, DER) over `authenticator_data || SHA-256(client_data_json)` is right
   for one of the person's active passkeys.
4. Only then parse the bytes. Refuse a member that appears twice anywhere, a missing or unknown
   member in the object itself, in `shown` or in `shown.follow_up`, and any `format` but the one
   above. Act only on the values inside.

The server also compares every value with its own record of the Ask and the response, and
refuses any difference (`422 bad_signature`). An unsigned `approved` is refused with
`422 signature_required`. No other outcome needs a signature.

## 8. Start a task

The person can ask, too. Offer only the topics an agent has said it takes tasks in (`agents`,
`task_topics`):

```
PUT /client/v1/tasks/{id}
{"agent": "otto.finance@fernhill.example", "topic": "finance/payments",
 "title": "Find out why the November bill is higher", "detail": null}
```

The app makes the id, so a task written on a plane is sent once. `always` is optional: a
way to give an agent a rule, or to change or end one. A task with `always` may go to any agent the
person allows, also in a topic where that agent takes no other tasks. "Change or end this" copies the
`topic` of its card. Started any other way, the app offers the topics of that agent's earlier Asks, and
leaves `topic` out only if none of them had one. It appears in the inbox as an
Ask of kind `task`. Say "Not picked up yet" until the agent touches it. The agent may ask back
on the same card, and closes it by saying what it did. `DELETE /client/v1/tasks/{id}` cancels
it, until the agent has used it (`409 used`).

## 9. Devices, settings, agents

**Devices.** `GET /client/v1/devices` →
`{"devices": [{"id", "name", "client_name", "status", "passkey", "created", "last_seen", "last_shown", "current"}]}`.
`status` is `new`, `pending`, `verified` or `revoked`. `last_shown` is when this device last
showed a notification: list it, because a phone that quietly stopped showing them looks just
like a quiet week. `PATCH /client/v1/devices/{id}` renames; `DELETE` revokes the device, its
tokens, its push subscription and its passkeys. A device signing itself out may add
`?keep_passkeys=true`, to sign in again with one.

**Passkeys.** `GET /client/v1/passkeys` lists them with their key ids;
`DELETE /client/v1/passkeys/{credential id}` revokes one. An approval signed by it that was not
used yet can no longer be used.

**Settings.** `GET` and `PUT /client/v1/settings`, the whole object:

```json
{
  "timezone": "Africa/Johannesburg",
  "quiet_hours": {"start": "23:00", "end": "07:00"},
  "reminder_hours": 24,
  "lock_screen": "title"
}
```

| Setting | Effect |
| --- | --- |
| `timezone`, `quiet_hours` | Nothing is released or pushed in quiet hours, except a critical Ask from an agent that may interrupt |
| `reminder_hours` | An Ask that waits for the person, follow-ups included, is pushed again this often, outside quiet hours |
| `lock_screen` | `title`: a notification shows the agent and the question, unless the Ask is private (section 10). `generic`: only that something is waiting |

**Agents.** `GET /client/v1/agents` →
`{"agents": [{"id", "name", "operator", "allowed", "may_interrupt", "task_topics", "last_seen"}]}`.
`PATCH /client/v1/agents/{agent}` changes `allowed` or `may_interrupt`. There is no limit on how
many Asks an agent may send: the person allows an agent, or stops it.

## 10. Notifications

The PWA uses Web Push. Subscribe with the server's VAPID key after a tap by the person, and
register the subscription on every start:

```
PUT /client/v1/pushers
{"kind": "webpush", "url": "<subscription.endpoint>", "keys": {"p256dh": "…", "auth": "…"}}
```

Messages are encrypted to the browser (RFC 8291), so the push service sees only their size and
timing. The service worker receives:

```json
{"event": "ask", "ask": "01JF3Q8Z5W7G2K4M9P6R1T3V5X", "revision": 1, "urgency": "normal", "counts": {"open": 2},
 "agent": "Otto (accounting)", "kind": "question", "title": "Close the Fernhill books for November?",
 "receipt": "https://inbox.fernhill.example/client/v1/receipts/<single-use token>"}
```

| `event` | Meaning |
| --- | --- |
| `ask` | New, a follow-up, released after quiet hours, or back after "Later" |
| `reminder` | Still waiting |
| `closed` | Withdrawn, expired, or an approval whose latest answer was `approved` and that was resolved `not_done` or `partly_done`. Replace its notification with one that says so, and leave that showing |
| `unused` | An approval ran out before its agent used it |
| `rule_not_kept` | The agent did not take on an `always` |

- **Always show a notification.** A browser that receives a push without showing one may
  silently end the subscription. If notifications are allowed but there is no subscription,
  subscribe again, or tell the person that they stopped.
- **Then send the receipt:** `POST` to the `receipt` address, with no token and no body. It works
  once, and sets `shown_at` on the Ask and `last_shown` on the device. "Sent" is not "shown".
- Use the Ask id as the notification's `tag`, so a reminder replaces the first one, and set
  `renotify: true` for `ask` and `reminder`, or the replacement makes no sound.
- **Private Asks:** without `title` when the Ask is an approval or has a `sensitive` fact. The
  same goes for its follow-ups.
- **Urgency** (RFC 8030): `high` for every push that shows something waiting (`ask`,
  `reminder`, `unused`, `rule_not_kept`) unless the Ask's urgency is `low`; `low` for those and
  for `closed`. Push services hold `normal` pushes back to save power: Apple's showed a
  sleeping device's Asks only when the app was opened.
- A push that fails is tried 3 more times. A person with no device to push to is a warning in
  the server's log.
- A simple answer (`choice`, `done`, `none`) may be a button on the notification. It sends
  the revision from the notification, never a newer one. An approval
  always opens the app.

## 11. Conformance

**Basic.** Discovery, sign-in, sync; questions, notices and alerts, with facts, quotations and
the recommendation; the person's own words on every answer; the TEST badge; the fallback for
unknown kinds and answer types; an offline outbox; `revision` and `409 changed`; push with
receipts.

**Full.** Basic, plus requests, follow-ups, "Later", signed approvals and changing them,
lasting answers, tasks, devices, settings and agents.

## Annex: device keys (not implemented)

A passkey belongs to the server's own origin, so an app by another author can't sign with one
unless the server's domain vouches for that app. This annex keeps the alternative on paper. **The
reference server doesn't implement it, and a server need not.**

A device key is an ECDSA P-256 key made in secure hardware (the Secure Enclave, the Android
Keystore), which needs the person's biometrics for every signature. Its key id is the RFC 7638
thumbprint of its public JWK.

- **Register:** `PUT /client/v1/device/key` with `{"jwk", "signature"}`, the signature being over
  `{"device", "key_id", "principal", "purpose": "hilp.device.enroll"}` as RFC 8785 canonical JSON.
  The device is then `pending`, and is vouched for as in section 3.
- **Approve:** sign the exact bytes of section 7 (ES256) and send
  `"proof": {"type": "device-key", "key_id": "…", "signature": "…"}`. The biometric prompt names the
  action.
