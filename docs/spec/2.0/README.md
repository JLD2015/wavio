# HILP 2.0, draft

> **Wavio runs this**, server and app, beside [2027-01](../README.md). It stays a draft until its
> version string is a date: small names may still change. What is different, and how agents
> and apps move over, is in [What changes](changes.md).

HILP lets a program ask a person something and act on the answer. An agent asks once and
stops; the person answers when it suits them; the agent reads the answer in a later run. Every
question is one durable **Ask** with a log that only grows, in the person's own Inbox.

| Interface | Between | Document |
| --- | --- | --- |
| Agent API | An agent (a scheduled task, a bot, any program) and a person's Inbox server | [`agent-api.md`](agent-api.md) |
| Client API | An app and the Inbox server | [`client-api.md`](client-api.md) |

## Conventions for both interfaces

The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119 and RFC 8174.

- **Transport.** HTTPS only. Bodies are UTF-8 JSON (`Content-Type: application/json`), at most
  256 KiB. An approval is at most 64 KiB, because all of it is signed.
- **Version.** Every Agent API and Client API request MUST send `HILP-Version`, and the responses
  carry it too. Discovery, sign-in, push receipts and `/healthz` don't need it. A missing
  header is refused with `400 version_required`, a version the server doesn't speak with
  `400 unsupported_version`. The final version string will be a date, as `2027-01` is. Until
  then this draft uses `2.0-draft`. The header is the only place the version appears: bodies
  don't repeat it. Discovery (`/.well-known/hilp`) lists the versions a server speaks.
- **Identifiers.** Asks, events and responses have [ULIDs](https://github.com/ulid/spec): 26
  characters of upper-case Crockford base32. The server makes an Ask's id. Whoever sends an
  event, a response or a task makes that one's id, so sending it twice is harmless.
- **Addresses.** People (principals) and agents are addressed like email, in lower case:
  `sam@fernhill.example`, `otto.accounting@fernhill.example`. The part after `@` of an agent's
  address is its **operator**, the domain that runs it.
- **Times.** RFC 3339 with a time zone. Servers answer in UTC (`…Z`).
- **Cursors** are opaque. Store the last one you received and send it back.
- **Idempotency.** An agent's Ask is identified by its `key` ([Agent API](agent-api.md), Ask).
  Everything else carries an id its sender chose: the same body again returns the existing
  object with `200` instead of `201`, and a different body under a taken id is refused with
  `422 idempotency_mismatch`.
- **Unknown things.** Unknown fields and unknown event types are ignored. An app shows an
  unknown `kind` or answer type with a fallback (Client API). **Nobody ever acts on a state or
  an outcome they don't know.**
- **Extensions** live under `ext`, named by a reverse domain name their owner controls
  (`example.fernhill.erpnext`).

## The messages

| Message | Made by | Carried as |
| --- | --- | --- |
| Ask | an agent | `POST /agent/v1/asks` |
| Update, follow-up, withdrawal | the agent | `POST /agent/v1/asks/{id}/events` |
| Response | the person, through an app | `PUT /client/v1/asks/{id}/responses/{rid}` |
| Use | the agent, just before it acts | `POST /agent/v1/asks/{id}/events` with `type: use` |
| Resolution | the agent, when it has acted | `POST /agent/v1/asks/{id}/events` with `type: resolve` |
| Task | the person, through an app | `PUT /client/v1/tasks/{id}` |

## Outcomes

A response has one outcome. It says what kind of answer this is, so an agent never has to
work it out from a label or from free text.

| Outcome | It means | On |
| --- | --- | --- |
| `approved` | Yes, do exactly this. Always signed on the person's device. The only outcome that authorizes an action | approvals only |
| `answered` | The answer, in the form the agent asked for | everything but approvals |
| `declined` | **No, don't do it; drop it** | everything |
| `other` | None of those: the person's own words, in `note` | everything |
| `question` | The person asks back, in `note` | everything |
| `deferred` | Ask me again at this time | everything |

## The states

| State | Meaning | Visible to apps |
| --- | --- | --- |
| `held` | Waiting for `not_before`, or for quiet hours to end | no |
| `delivered` | Released to the person's apps and pushed. It doesn't say a phone showed it: `shown_at` does | yes |
| `seen` | Opened in an app | yes |
| `answered` | There is an answer, and it is the agent's turn | yes |
| `input_required` | The agent asked a follow-up on the same Ask | yes |
| `resolved` | The agent recorded what it did (closed) | yes |
| `expired` | `expires` passed without an answer, or with an approval nobody used (closed) | yes |
| `withdrawn` | The agent no longer needs it, or replaced it (closed) | yes |

```
held ──> delivered ──> seen ──> answered ──> resolved
                                 │    ▲
                                 ▼    │
                             input_required

unanswered, or approved and never used ──> expired, when expires passes
not closed ──> withdrawn or resolved, by the agent
```

An Ask that was used is only ever resolved. Putting an Ask off is not a state: it stays
`seen` (or `input_required`) and carries `deferred_until`.

## Errors

Errors are RFC 9457 problem details (`Content-Type: application/problem+json`):

```json
{"type": "about:blank", "title": "Conflict", "status": 409, "code": "changed", "detail": "the Ask is at revision 3"}
```

Act on `status` and `code`; `detail` is for people and logs.

| Status | Code | Meaning |
| --- | --- | --- |
| 400 | `version_required`, `unsupported_version`, `bad_json`, `bad_cursor` | The request can't be read |
| 401 | `unauthorized` | Missing, invalid, expired or revoked token |
| 403 | `device_unverified`, `proof_required` | The device or the new passkey isn't vouched for yet (Client API) |
| 403 | `not_allowed`, `forbidden` | The person has not allowed this agent, or an agent acted on another's Ask |
| 404 | `not_found` | No such object, or not yours |
| 409 | `answered` | This `key` already has an answer waiting. The reply carries the Ask and the answer |
| 409 | `key_in_use` | This `key` belongs to an open Ask of another kind, action or answer |
| 409 | `already_answered` | There is an answer already. On an approval, a new one must say which it replaces |
| 409 | `changed` | The Ask changed after the person saw it |
| 409 | `used`, `not_used` | The Ask was already used; or an approval is being closed as done without a `use` |
| 409 | `expired`, `closed`, `wrong_state`, `key_exists`, `conflict` | The object's state doesn't allow this |
| 413 | `too_large` | Body over its limit |
| 415 | `unsupported_media_type` | Not `application/json` |
| 422 | `invalid`, `unsupported_extension`, `idempotency_mismatch`, `signature_required`, `bad_signature`, `bad_challenge`, `bad_credential` | Readable, but not valid |
| 500, 503 | `internal`, `unavailable` | Retry later with backoff |

## Test vectors

[`vectors/approvals.json`](vectors/approvals.json) holds signed approvals to accept and to refuse,
each with its reason. [`vectors/actions.json`](vectors/actions.json) holds pairs of actions that are,
or aren't, the same. A check of a signature or an action isn't finished until it agrees with all
of them.

## Health

`GET /healthz` is for an outside watcher. It fails when the server's scheduler has not run for
2 minutes, or while a critical Ask that isn't closed was released 10 minutes ago or more and no
device has shown or opened it. A dead server can't say that it is dead, so something else has to look.
