# HILP Agent API, version 2027-01

This is how an agent asks a person something and reads the answer. It is designed for
agents that are **short scheduled runs**: an agent asks in one run and reads the answer in a
later one, with nothing open in between. Conventions (version header, ids, times, errors)
are in [`README.md`](README.md).

A run does three things, in this order:

1. **Sync:** `GET /agent/v1/changes?since=<stored cursor>`; apply every new Response, then
   store the new cursor.
2. **Close the loop:** for each answer acted on, `POST …/events` with `type: resolve`, saying
   what was done.
3. **Ask:** before asking, read `GET /agent/v1/policies` (the person may already have
   answered for good); then `PUT /agent/v1/asks/{new ULID}`.

## Authentication

Each agent has a bearer token, made by the server's operator:

```
hilpd agent add otto.accounting@fernhill.example sam@fernhill.example "Otto (accounting)"
```

The token (`hag_…`) is shown once. Keep it as a secret of the agent's environment (a
variable such as `HILP_TOKEN`). Send it as
`Authorization: Bearer hag_…` with `HILP-Version: 2027-01`. The agent's address is its
identity: every Ask it creates must name it in `agent`, and the person's app shows it as
verified. An agent may ask only principals who have allowed it (the operator's `agent add`
or `agent grant`; the person can turn an agent off in their app).

`GET /agent/v1/me` → `{"id", "name", "operator", "principals": [...]}`.

Federation (agents of another operator signing requests with RFC 9421 HTTP Message
Signatures and keys at their domain's `/.well-known/hilp`) is specified in the design but
not in this version: every agent today has a token on the person's own server.

## Create an Ask

```
PUT /agent/v1/asks/{id}
```

```json
{
  "hilp": "2027-01",
  "id": "01JF3Q8Z5W7G2K4M9P6R1T3V5X",
  "agent": "otto.accounting@fernhill.example",
  "principal": "sam@fernhill.example",
  "topic": "accounting/audit",
  "kind": "approval",
  "mode": "live",
  "title": "Book the Fernhill year-end close for FY2026?",
  "detail": "optional longer plain text",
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
  "dedupe": "accounting/ye-close/fernhill/FY2026"
}
```

| Field | Rules |
| --- | --- |
| `hilp` | `2027-01` |
| `id` | A ULID the agent makes, equal to the path. Make it once and keep it with the work item, so a retried create (after a crash or a timeout) is harmless |
| `agent` | The authenticated agent's address |
| `principal` | Who is asked |
| `topic` | Optional, lower-case segments: `accounting/vat201`. Groups Asks in the app and scopes standing rules |
| `kind` | `question`, `approval`, `request`, `notice`, `alert` |
| `mode` | `live` or `test`. `test` replaces `[DRY RUN]`; a test answer can never authorize a live action, because the mode is in the action digest and in the signed response |
| `title` | Required, plain text, at most 200 characters: the question itself, in one line |
| `detail` | Optional plain text, at most 20,000 characters (a report, a memo) |
| `facts` | Up to 50, each `{text, source, at}`. Another party's own words go in `quote`, with `untrusted: true` (required), so apps show them as a quotation and never as yours. `sensitive: true` keeps a fact off lock screens and previews |
| `recommendation` | Required for `question` and `approval`: the answer you recommend (`option`, or `value` for other types) and its `reason`, so "OK" is a complete reply |
| `answer` | What answer is wanted; see the Client API (Values by answer type). Defaults: `none` for notices and alerts, `done` for requests. Choice and multi have 1 to 20 options with ids of letters, digits, `.`, `_`, `-`; an option with `text: required` carries free text ("Otto may say: …"). Every answer may carry the person's note in `value.text`, whatever its type: read it, and where it qualifies the answer, it wins. And whatever the type, the value may be `{"text": "…"}` alone: the person's own answer in place of the ones you offered. Act on what it says, within what you may do; it is never an approval of an `action`, and if it is unclear, ask back with a `follow_up` (Client API, Values by answer type) |
| `action` | Approvals only, and required there: `type`, `params` (an object) and `digest` (below) |
| `assurance` | `A1` (a signed-in app; the default) or `A2` (a biometric passkey or device-key signature; the default for approvals). A2 only on approvals |
| `urgency` | `low`, `normal` (default) or `critical`. A hint: the person's settings decide what breaks quiet hours (by default only `critical`) |
| `not_before` | Optional: don't show it before then |
| `expires` | Required, in the future, within a year. After it no answer is accepted, and the Ask becomes `expired` |
| `dedupe` | Optional key: an open Ask with the same key, kind, mode, assurance and action from the same operator absorbs this one, so the person sees one card; every agent gets the answer |
| `ext`, `critical` | Extensions, by reverse domain name. This server implements none, so an Ask naming any in `critical` is refused with `422 unsupported_extension` |

Answers:

- `201` with the Ask view (the same shape the Client API shows, plus `merged_into` when it was
  deduplicated), in `state` `delivered`, or `held` until `not_before` or the end of quiet
  hours. The server pushes the person's devices when it delivers.
- `200` if this exact Ask exists (a retry); `422 idempotency_mismatch` if the id is taken
  with another body.
- `403 not_allowed` if the principal has not allowed this agent; `429 rate_limited` past the
  principal's daily limit for the agent (alerts don't count); `422` for anything invalid,
  with the reason in `detail`.

### The action digest

An approval is bound to one exact action. The digest is:

```
"sha-256=" + base64url_nopad( SHA-256( JCS({"mode": <mode>, "params": <params>, "type": <type>}) ) )
```

where JCS is RFC 8785 (members sorted, no whitespace). The server recomputes it and refuses
a mismatch (`422 digest_mismatch`, with the expected value in `detail`). Put amounts in
`params` as decimal strings with their currency (`"-16350.00 ZAR"`), not floats.

Example: `mode` `live`, `type` `erpnext.period-close`, `params`
`{"year": "FY2026", "company": "Fernhill", "net": "-16350.00 ZAR"}` canonicalize to

```
{"mode":"live","params":{"company":"Fernhill","net":"-16350.00 ZAR","year":"FY2026"},"type":"erpnext.period-close"}
```

and the digest is `sha-256=Nus7eXz38kcFqU2UwRjHxaDzGgEOt77UCkhSMTA97ZI`.

## Change an Ask

```
POST /agent/v1/asks/{id}/events
```

Every event has an `id` (a new ULID) and a `type`. Events are idempotent by `id`.

| `type` | Body | When | Effect |
| --- | --- | --- | --- |
| `update` | any of `title`, `detail`, `facts`, `urgency`, `expires`, `not_before` | before it is answered | The Ask changes in place; raising urgency re-notifies. The action can't change: withdraw and ask again |
| `follow_up` | `title`, `answer`, optional `detail`, `facts`, `recommendation` | `answered` | One more question on the same card (the person asked back, or the answer was unclear). State `input_required`; the person's next response sets `follow_up` to this event's id |
| `withdraw` | optional `reason`, `superseded_by` (the replacing Ask's id) | any open state | `withdrawn`. The Ask leaves the inbox, its notification is taken off the person's devices, and its card shows it is no longer needed, with the reason |
| `resolve` | `text` (what was done, required), `result` (`done`, `not_done`, `partly_done`; default `done`), `response` (the response acted on) | any open state | `resolved`. Close every Ask you acted on, and requests once your own check confirms the thing was done |

**Withdraw what no longer needs the person.** An agent SHOULD check its open Asks at the
start of each run and withdraw any that the world has overtaken: the person did the thing
themselves (replied to the email, paid the bill), the condition behind an alert is over, or
the question no longer applies. The `reason` says what changed, in a short sentence the
person will read ("You replied to Anna yourself at 06:40"). An Ask the person has already
answered is not withdrawn: act on the answer, or `resolve` it saying why it was not needed.

Each returns `201` with the Ask view and its `log`, or `200` for a retried event.
`409 closed` if the Ask is already `resolved`, `expired` or `withdrawn`.

## Read answers: sync

```
GET /agent/v1/changes?since=<cursor>&limit=<1..1000, default 100>&timeout=<0..60>
```

```json
{
  "cursor": "1871",
  "more": false,
  "events": [
    {"seq": 1869, "id": "01JF3TB7…", "ask": "01JF3Q8Z…", "type": "response", "actor": "sam@fernhill.example",
     "state": "answered", "at": "2026-12-08T05:12:45.120000Z",
     "body": {"id": "01JF3TB7…", "ask": "01JF3Q8Z…", "outcome": "answered", "value": {"option": "approve"},
              "at": "2026-12-08T05:12:44Z", "proof": {"type": "webauthn", "key_id": "…", "credential_id": "…", "client_data_json": "…", "authenticator_data": "…", "signature": "…"},
              "by": "sam@fernhill.example", "via": "https://…/app/client.json", "device": "dev_3f2a…",
              "assurance": "A2", "received": "2026-12-08T05:12:45.120000Z"}}
  ]
}
```

Every event on this agent's Asks after the cursor, oldest first. Store `cursor` only after
the events are applied; if `more` is true, call again. With no `since`, it starts from the
beginning. `timeout` makes it wait for the next event (for agents that stay running).

Event types: `created`, `state` (`held`, `delivered`, `seen`, `expired`, with a `reason`),
`merged` and `promoted` (deduplication), `also_for`, `updated`, `follow_up`, `response`,
`reminded`, `withdrawn`, `resolved`. Each carries the Ask's `state` after it. A run normally
acts on `response` (and on `expired`, to stop waiting).

**Apply each response once.** Record the response `id` with what you did, and put it in your
`resolve` event; a run that crashed and retries then sees it has already acted.

`GET /agent/v1/asks/{id}` returns one Ask with its full `log`.

## Before acting on an approval

The server has already checked the signature, but whoever executes the action should check
it again, so that trust does not rest on the server alone:

1. Recompute the digest from the **live** parameters you are about to execute. If it is not
   the Ask's `action.digest`, don't act: ask again.
2. Take the response: `outcome` must be `answered`, `assurance` `A2`, `mode` `live`, the
   value the one that approves, and `received` before `expires`.
3. Fetch the principal's keys:
   `GET /agent/v1/principals/{principal}/keys` →
   `{"keys": [{"type", "key_id", "device", "device_name", "jwk", "status", "verified", "revoked"}]}`.
   `type` is `device-key` or `webauthn`; a `webauthn` key also has `credential_id`,
   `rp_id` and `origin`. The key with the response's `proof.key_id` (the server fills it in
   for a passkey) must have been verified before, and not revoked before, the response was
   received.
4. Rebuild the response payload (Client API, section 7) from the Ask and the response, then:
   - `device-key`: verify `proof.signature` over the payload with that JWK (ES256);
   - `webauthn`: decode `proof.client_data_json` and check `type` is `webauthn.get`,
     `challenge` is base64url(SHA-256(payload)) and `origin` is the key's `origin`; check
     that `proof.authenticator_data` starts with SHA-256(`rp_id`) and has the user-present
     and user-verified flags (bits 0 and 2 of byte 32); then verify `proof.signature` (DER)
     over `authenticator_data || SHA-256(client_data_json bytes)` with that JWK (ES256).
5. Record the response id as consumed, act, and `resolve` with that id. An approval is used
   once.

## Standing rules

```
GET /agent/v1/policies?principal=<p>&topic=<t>
```

```json
{"policies": [{"id": "pol_…", "principal": "sam@fernhill.example", "topic": "server/audit",
               "text": "Always restart it above 90%", "response": "01JF…", "created": "…"}]}
```

Rules the person attached to an answer of yours. A rule with topic `server` applies to
`server/audit` too; one with an empty topic applies to everything you ask. Read them before
asking; when one settles the question, act on it and don't ask.

## Example with curl

```sh
H=(-H "Authorization: Bearer $HILP_TOKEN" -H "HILP-Version: 2027-01" -H "Content-Type: application/json")
S=https://inbox.fernhill.example

# 1. Sync
curl -s "${H[@]}" "$S/agent/v1/changes?since=$(cat cursor)" > changes.json

# 2. Ask
ID=$(python3 -c 'import os,time;c="0123456789ABCDEFGHJKMNPQRSTVWXYZ";n=(int(time.time()*1000)<<80)|int.from_bytes(os.urandom(10),"big");print("".join(c[(n>>(5*i))&31] for i in range(25,-1,-1)))')
curl -s -X PUT "${H[@]}" "$S/agent/v1/asks/$ID" -d '{
  "hilp": "2027-01", "id": "'$ID'", "agent": "otto.server@fernhill.example",
  "principal": "sam@fernhill.example", "topic": "server/audit", "kind": "question", "mode": "live",
  "title": "Restart the website container?",
  "facts": [{"text": "Memory at 94% for 3 hours", "source": "docker stats", "at": "2026-12-08T02:10:00+02:00"}],
  "recommendation": {"option": "yes", "reason": "It frees memory and takes 5 seconds"},
  "answer": {"type": "choice", "options": [{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}]},
  "expires": "2026-12-10T07:00:00+02:00"}'

# 3. Later: resolve
curl -s -X POST "${H[@]}" "$S/agent/v1/asks/$ID/events" -d '{"id": "<new ULID>", "type": "resolve", "response": "<response id>", "text": "Restarted at 07:14; memory 41%"}'
```

## If the server can't be reached

There is no fallback channel. An agent that cannot reach the server keeps the Asks it meant
to make (with their ids) and retries at its next run, changing nothing it would have asked
about. The person's app raises its own alert when it has not synced for a while.
