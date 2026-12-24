# Decisions for the reference server (version 2027-01)

The protocol's design left some questions open. Building the server needed an answer to
each. Each can be revisited while the protocol is a draft.

## From the design's open questions

| Question | Taken | Why |
| --- | --- | --- |
| Build our own Inbox server, or adopt a product | **Build it** (this repository) | The design's recommendation: the core is small, and owning the reference is what makes it a protocol |
| A2 biometric signatures for money from version 1 | **Yes.** Approvals default to `assurance: A2`; the server refuses an unsigned "approve" | The design's recommendation: what moves money should be signed by the person, not by a session |
| End-to-end encryption in version 1 | **No.** The server can read Asks; push never carries content; `ext` and `critical` let an encryption extension be added later without breaking anything | The design's recommendation, since the person hosts their own server |
| Passkeys | **Yes, from version 1, in the PWA** (a PWA, not native apps). Each device registers a passkey bound to the server's own host (`rp.id`), user verification required. An A2 approval is a WebAuthn assertion whose challenge is the SHA-256 of the canonical response payload, so it signs that exact answer. Sign-in stays a password plus an optional authenticator code (TOTP), on the server's own page; passkey sign-in can follow | A passkey is the only hardware-backed, biometric signing key a web page can use, and binding the challenge to the payload gives the same guarantee as a native device key |
| Native or cross-platform apps | **A PWA** (no app store review stands between a fix and the people using it), served by the same compose stack at `/app/`. The native device-key path (`device-key` proofs, `gateway` pushers) stays in the protocol for anyone else's native apps, but the reference stack runs no push gateway | No app store review; one code base for iPhone, Android and desktop |
| Publish openly | **Yes.** The protocol is HILP; the server, the app and the hosted service are Wavio. The code is under the AGPL | An open protocol needs an open reference |

## Choices the design did not settle

- **Go and SQLite.** One static binary, no runtime, a 9 MB image; one database file, so a
  backup is one file (`hilpd backup`). One person's inbox is a tiny workload for SQLite in
  WAL mode. Postgres can be added behind the same queries if a hosted, many-user server is
  ever wanted.
- **The compose stack** is two containers: `hilpd` and Caddy, which gets the TLS certificate
  and serves the PWA's files at `/app/`. No Apple or Google credentials are needed: `hilpd`
  sends Web Push (RFC 8030, encrypted per RFC 8291, VAPID per RFC 8292) to whatever push
  service the browser chose, with a VAPID key it makes on first start.
- **The PWA's origin is the server's origin.** Its client id is `https://<host>/app/client.json`
  (served by `hilpd`, so it always names this host), passkeys use `rp.id` = the host, and the
  server accepts WebAuthn `clientDataJSON.origin` only when it equals the server's own origin.
  A PWA served from elsewhere would need its own origin listed; not supported in version 1.
- **Attestation is not checked.** Passkeys are registered with `attestation: "none"`; the
  server trusts the key because the signed-in device registered it, and later devices are
  vouched for as before. Synced passkeys (iCloud Keychain, Google Password Manager) are
  welcome: a new device that already holds an active passkey verifies itself with it
  (`device/verify-self`).
- **Revoking a device revokes the passkeys registered from it**, wherever they have synced
  to: a lost phone's passkey may be in the same iCloud or Google account as the thief's copy.
  A device that verified itself with that synced passkey then registers its own. Passkeys
  can also be revoked one by one (`DELETE /client/v1/passkeys/{id}`).
- **Notifications say who is asking and what, except for private Asks** (2026-12-08, the
  owner's first real notification: "Could the notifications we receive be more specific").
  With `lock_screen: "title"`, now the default, Web Push carries the agent's name, the Ask's
  kind and its title, besides the event, the Ask id, the urgency and the open count. The
  payload is encrypted end to end to the browser (RFC 8291), so Apple's, Google's and
  Mozilla's push services can't read it; what remains is the lock screen, which anyone
  holding the phone can read. So an Ask with a `sensitive` fact, an `action` (a payment, an
  order, an unlock) or assurance `A2` shows only the agent and its kind ("Needs your
  approval"), and `lock_screen: "generic"` still hides everything. `sync` events are not
  pushed to browsers: iOS and Chrome require every push to show a notification, so a silent
  push is impossible; the PWA syncs when opened. Native gateway and UnifiedPush pushes carry
  no preview: those payloads are not encrypted to the device.
- **The offline alert needs the PWA to be opened.** A closed PWA can't run in the background
  on iOS, so it can't notice it hasn't synced for `offline_alert_hours`; it warns when next
  opened. The server could push such an alert in future, since it knows when a device last
  synced.
- **Agents authenticate with bearer tokens** issued by the operator (`hilpd agent add`).
  RFC 9421 signatures between servers (federation) wait until an agent of another operator
  needs to ask.
- **API paths** are versioned (`/agent/v1`, `/client/v1`) and found through discovery, rather
  than the bare `/asks` of the design's sketch.
- **Devices are trusted on first use, then vouched for.** A principal's first device is
  verified when it enrolls its key; every later device must be verified by a signature from
  an existing one (or by the operator, `hilpd device verify`). A device that isn't verified
  can't read the inbox, so a stolen password alone doesn't reveal it.
- **"Delivered" means released to the apps and pushed**, not confirmed on a screen; `seen`
  is the app's report that the person opened it.
- **Held Asks are invisible** to apps until quiet hours end or `not_before` passes (nothing
  arrives at once at night), except urgencies the person lets break through
  (default: `critical`).
- **Reminders** come every `reminder_hours` (default 24) outside quiet hours; after
  `escalate_after` (default 5), a `low` Ask becomes `normal`. They never create a second
  Ask.
- **Delegation** of an answer to another person is refused with `422 unsupported` in this
  version; it needs a second principal to be useful.
- **Webhooks to agents** (`reply_to_agent` in the design) are not sent: agents sync, and an
  agent that stays running can long-poll `changes`.
- **Attachments** (formal reports as documents) are not in this version; `detail` holds up to
  20,000 characters of text. A document extension is the next step before the reports move.
- **Defaults** are: time zone Africa/Johannesburg, quiet hours
  23:00 to 07:00, only critical breaks through, the app's offline
  alert after 6 hours.
- **No daily limit on Asks** (owner, 2026-12-10: "we need to lift this limit. There
  shouldn't be one", "This shouldn't be a setting."): an agent may send as many Asks as it
  needs; the person controls an agent by allowing or stopping it. The 10-a-day default, the
  setting and the per-agent override were removed; `daily_limit` sent by older apps is ignored.
- **The first account is set up from a phone.** While a server has no account, `hilpd serve`
  logs a one-time setup link, and `hilpd setup-link [address]` makes one on demand. A link is
  a 256-bit token kept only as its hash, works once, for 30 minutes, and is used up only by
  submitting the form (a messenger's link preview doesn't spend it). A link without an
  address works only while no account exists; one with an address is the operator's explicit
  choice, and creates that account or sets a new password for it. The person then signs in
  as usual, and their first device becomes verified when it enrolls its passkey.
- **Every answer can carry a note** (owner, 2026-12-09: "not all Wavio notifications allow
  me to leave a note when I answer. They have to as sometimes answers are nuanced."): every
  answer type accepts an optional `value.text`, and the app shows a note box on every
  answer, decline and put-off. Before, a choice option took text only if the agent marked it
  `text: optional`, and number, amount, date, form and alert answers took none.
- **The person can type their own answer** (owner, 2026-12-10: "sometimes the suggested
  answers don't capture what the answer is supposed to be. There need to be suggested answers
  or we need to be able to type an answer."): on every answer type, `value` may be
  `{"text": "…"}` alone, the person's own answer in place of the offered ones. The app shows
  "Something else" as the last option of a choice and "Type your own answer" on confirm,
  multi, number, amount, date, form and done answers. A note qualifies an offered answer; an
  own answer replaces it.
- **A verified device adds a passkey only with a proof by an existing credential** (owner,
  2026-12-16, "yes" in Wavio to the code audit's W-14 question). Before, a verified device's
  bearer token alone registered a passkey that was active at once, so a leaked one-hour
  access token became a lasting key that signs A2 approvals. Now `POST
  /client/v1/webauthn/register` from a verified device needs a passkey assertion (or a native
  device-key signature) over a `hilp.passkey.add` payload naming the device and the new key,
  else `403 proof_required`. A breaking Client API change for a verified device only; it
  stays `2027-01` without a side-by-side old version, because the old behaviour is the hole
  itself, the agent side is untouched, and the PWA never registers a passkey from a verified
  device (it does so only while the device is `new`), so no shipped client changes
  (2026-12-20).
- **A passkey signs you in by itself** (owner, 2026-12-22: "Clean up the wavio sign in process.
  Should it not just have logged on with my passkey? I’m being asked for email addresses,
  names etc."). The app's first button is "Sign in with passkey"; the address, the password and
  the authenticator code are only for an account's first device or one without the passkey, and
  no page asks for a device name. A passkey is something the person has plus Face ID, Touch ID
  or the device code, and the same passkey already signs A2 approvals and verified new
  devices, so it needs no second factor. Only `active` passkeys work, each challenge works
  once, for 5 minutes, and only for the server's own app. Signing out now keeps the device's
  passkey (before, it revoked it, which would have made signing in again with it impossible);
  removing a device from another one still revokes it. Compatible: a new grant, endpoint and
  optional parameter; the password flow and native apps are unchanged.

# HILP 2.0 (2026-12-24)

Built on the owner's word: "Now I'd like you to go and update wavio to be compliant with HILP 2.0."
What changed in the protocol, and why, is in [`docs/spec/2.0/changes.md`](spec/2.0/changes.md).
How this server and app do it, where the text left room:

- **Both versions, one inbox.** The `HILP-Version` header picks the version of each request. An
  Ask keeps the one it was made under (`made_under`). Whatever is read in the other version is
  translated: a 2.0 `note` is `value.text` to a 2027-01 agent, and `other` is `{"text"}` alone. A
  2027-01 approval is shown, signed and checked the 2027-01 way until it closes. So agents move
  one at a time.
- **An agent has moved once it has spoken 2.0**, and stays moved, because one token can serve
  several programs. Only then does the app offer it tasks.
- **An agent says at `agent add` whether it may interrupt** (`--may-interrupt=yes|no`, no default). For
  agents that were there before, it follows the person's old `breakthrough` setting.
- **An approval works only after every line of its action was on the screen.** The app watches both
  ends of each row. A tap before that goes to the first line not yet seen.
- **`POST /asks` on a used key** answers `409 answered` with `used` set, so a run that died after
  `use` learns it from the first call it makes.
- **A `rule` in `resolve` where there was no wish is refused** (`422`): an agent can't claim that
  the person gave it a standing instruction.
- **`/healthz` fails while a critical Ask has reached nobody for 10 minutes**, as the text says, so
  the outside watcher now also reports a phone that went quiet.
- **Test vectors** are made by `go test ./internal/server -run Vectors -update` and checked by every
  test run; `tools/check-vectors.py` checks them against the agents' helper.
