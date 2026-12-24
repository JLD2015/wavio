# HILP specification, version 2027-01

Status: draft, implemented by the reference server in this repository (`cmd/hilpd`). This is the
version to build against. The next one, [HILP 2.0](2.0/README.md), is a draft that nothing runs yet.

HILP has three interfaces. Each is normative on its own, so that servers, apps and gateways
from different authors work together, the way SMTP, IMAP and JMAP do for mail.

| Interface | Between | Document |
| --- | --- | --- |
| Agent API | An agent (a scheduled task, a bot, any program) and a person's Inbox server | [`agent-api.md`](agent-api.md) |
| Client API | An app (the PWA, or anyone's native or web app) and the Inbox server | [`client-api.md`](client-api.md) |
| Push gateway API (optional) | An Inbox server and the push gateway of a native app's publisher | [`push-gateway.md`](push-gateway.md) |

The choices this version made, and their reasons, are in [`../decisions.md`](../decisions.md).

## Conventions for every interface

The key words MUST, SHOULD and MAY are used as in RFC 2119 and RFC 8174.

- **Transport.** HTTPS only (HTTP/1.1 or HTTP/2). Bodies are UTF-8 JSON
  (`Content-Type: application/json`), at most 256 KiB.
- **Version.** Every Agent API and Client API request MUST send `HILP-Version: 2027-01`. A
  missing header is refused with `400 version_required`, another version with
  `400 unsupported_version`. Responses carry the same header. Discovery
  (`/.well-known/hilp`) lists the versions a server speaks. A server never guesses
  (RFC 9413).
- **Identifiers.** Asks, events and responses are identified by
  [ULIDs](https://github.com/ulid/spec): 26 characters of upper-case Crockford base32, made by
  the party that creates the object, so a retried create is harmless. Devices (`dev_…`),
  pushers (`psh_…`) and policies (`pol_…`) get ids from the server.
- **Addresses.** Principals (people) and agents are addressed like email,
  `sam@fernhill.example`, `otto.accounting@fernhill.example`: lower case. The part
  after `@` of an agent's address is its **operator**, the domain that runs it.
- **Times.** RFC 3339 with a time zone, such as `2026-12-08T07:00:00+02:00`. Servers answer in
  UTC (`…Z`), with microseconds.
- **Cursors** are opaque strings. Store the last one you received and send it back; never
  build one.
- **Idempotency.** Every create is a `PUT` to an id the caller chose, or carries an id in its
  body. Sending the same body again returns the existing object with `200` (instead of
  `201`); a different body under an id that is taken is refused with
  `422 idempotency_mismatch`.
- **Unknown fields** in a request or a response are ignored, unless named in an Ask's
  `critical` list (see the Agent API). Unknown enum values are errors, except an Ask's `kind`
  and `answer.type`, which clients render with the fallback described in the Client API.
- **Extensions** are named by a reverse domain name their owner controls
  (`example.fernhill.erpnext`), never `X-`, and live under `ext`.

## Errors

Errors are RFC 9457 problem details (`Content-Type: application/problem+json`):

```json
{"type": "about:blank", "title": "Conflict", "status": 409, "code": "already_answered", "detail": "the Ask is answered"}
```

Act on `status` and `code`; `detail` is for people and logs.

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `version_required`, `unsupported_version` | The `HILP-Version` header is missing or not spoken here |
| 400 | `bad_json`, `bad_cursor` | The body is not JSON, or a cursor is not one the server gave |
| 401 | `unauthorized` | Missing, invalid, expired or revoked token. Apps refresh their token once, then sign in again |
| 403 | `device_unverified` | The app's passkey or device key is not registered, or the device is not yet verified (Client API, section 3) |
| 403 | `not_allowed`, `forbidden` | The principal has not allowed this agent; or an agent acted as another |
| 404 | `not_found` | No such object, or not yours |
| 409 | `already_answered`, `not_answerable`, `expired`, `closed`, `wrong_state`, `key_exists`, `conflict` | The object's state does not allow this |
| 413 | `too_large` | Body over 256 KiB |
| 415 | `unsupported_media_type` | Not `application/json` |
| 422 | `invalid`, `digest_mismatch`, `unsupported_extension`, `unsupported`, `idempotency_mismatch`, `bad_signature`, `assurance_required`, `bad_challenge`, `bad_credential` | The request is well-formed JSON but not valid |
| 500, 503 | `internal`, `unavailable` | Retry later with backoff |

## The four messages and the states

| Message | Made by | Carried as |
| --- | --- | --- |
| Ask | an agent | `PUT /agent/v1/asks/{id}` |
| Update (update, follow-up, withdraw) | the agent | `POST /agent/v1/asks/{id}/events` |
| Response | the principal, through an app | `PUT /client/v1/asks/{id}/responses/{rid}` |
| Resolution | the agent | `POST /agent/v1/asks/{id}/events` with `type: resolve` |

Every message is an immutable event in the Ask's log; the Ask's current form is its log
replayed. The states:

| State | Meaning | Visible to apps |
| --- | --- | --- |
| `submitted` | Accepted and valid; the server is deciding delivery | no |
| `held` | Waiting for `not_before` or for the principal's quiet hours to end | no |
| `delivered` | Released to the principal's apps and pushed | yes |
| `seen` | Opened in an app | yes |
| `answered` | A Response is recorded; the agent has not yet acted | yes |
| `input_required` | The agent asked a follow-up on the same Ask | yes |
| `resolved` | The agent recorded what it did (terminal) | yes |
| `expired` | `expires` passed without an answer (terminal) | yes |
| `withdrawn` | The agent no longer needs it, or replaced it (terminal) | yes |

```
submitted ─┬─> held ──> delivered ──> seen ──> answered ──> resolved
           └──────────> delivered ─────────────> answered <──> input_required
any unanswered state (submitted to seen, input_required) ──> expired, when expires passes
any open state ──> withdrawn or resolved, by the agent
```
