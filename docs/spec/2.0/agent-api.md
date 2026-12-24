# HILP 2.0 Agent API, draft

> Wavio runs this. The version before it is the [2027-01 Agent API](../agent-api.md).

This is how an agent asks a person something and reads the answer. It is made for agents that
are **short scheduled runs**: ask in one run, read the answer in a later one, keep nothing open
in between, and lose nothing if a run dies halfway. The version header, ids, times, states and
errors are in the [overview](README.md).

A run does three things, in this order:

1. **Look:** `GET /agent/v1/asks?state=open` gives everything still going, with its latest
   answer. There is no cursor to keep.
2. **Finish:** on `approved`, `answered` or `other`, `use` the answer, do the work, then `resolve`,
   saying what was done. On `declined`, don't do it, and resolve `not_done`. On `question`, answer
   with a `follow_up`. An Ask whose `used` is already set was spent by an earlier run: check what
   happened, then resolve it. If it has an `always` that isn't in your instructions yet, leave it open
   and follow it (Answers that should last). Withdraw what no longer needs the person.
3. **Ask:** `POST /agent/v1/asks`, with a `key` that names the matter.

## Authentication

Each agent has a bearer token, made by the server's operator and shown once. Send it as
`Authorization: Bearer hag_…`. The token says who the agent is, so an Ask doesn't repeat it, and
the person's app shows the agent as verified. An agent may ask only people who have allowed it,
and they can turn it off in their app.

`GET /agent/v1/me` → `{"id", "name", "operator", "principals": [...], "may_interrupt": false}`.

`may_interrupt` is the person's switch, one for each agent: may its critical Asks break their
quiet hours? The operator has to choose when adding an agent, and the person can change it in
the app.

## Ask

```
POST /agent/v1/asks
```

The smallest Ask is a key and a title:

```json
{"key": "server/update-day", "title": "Which day suits you for the server update?"}
```

That is a question, answered in the person's own words, open for 14 days. An approval says
more, because more hangs on it:

```json
{
  "key": "payments/INV-2026-11-0931",
  "kind": "approval",
  "mode": "live",
  "topic": "finance/payments",
  "title": "Pay Northgrid Energy $18,420.55 for November?",
  "facts": [
    {"text": "The invoice matches the meter readings", "source": "Invoice INV-2026-11-0931", "at": "2026-12-08T03:41:00Z"},
    {"text": "The supplier wrote:", "quote": "Please settle by the 15th", "untrusted": true, "source": "email, 7 Dec"}
  ],
  "recommendation": {"outcome": "approved", "reason": "Complete, and due on the 15th"},
  "action": {"type": "bank.payment", "params": {"to": "Northgrid Energy", "amount": "18420.55 USD", "reference": "INV-2026-11-0931"}},
  "expires": "2026-12-09T17:00:00Z"
}
```

| Field | Rules |
| --- | --- |
| `key` | Required. Names the matter, not the attempt: `payments/INV-2026-11-0931`. Unique among this agent's Asks that aren't closed, in each `mode` |
| `title` | Required. The question itself, in one line of plain text, at most 200 characters |
| `kind` | `question` (the default), `approval`, `request` (something only the person can do), `notice`, `alert` |
| `principal` | Who is asked. Needed only if the token has more than one |
| `mode` | `live` (the default) or `test`. Required on approvals. A test answer can never authorize a live action |
| `topic` | Optional, lower-case segments: `finance/payments`. Groups Asks |
| `detail` | Optional plain text, at most 20,000 characters |
| `facts` | Up to 50, each `{text, source, at}`. Another party's own words go in `quote`, with `untrusted: true`, so apps show them as a quotation and never as yours. `sensitive: true` keeps a fact off lock screens |
| `recommendation` | What you would do and why. Required on approvals (`outcome`: `approved` or `declined`) and on `choice` questions (`option`); other questions may give a `value`. Always with a `reason` |
| `answer` | What answer you want (below). Defaults: `text` for a question, `done` for a request, `none` for a notice or an alert. Never on an approval |
| `action` | Required on approvals and only there: `type` (`a-z 0-9 . _ -`) and `params`, an object. Write amounts as strings with their currency |
| `urgency` | `normal` (the default) or `critical` |
| `not_before` | Optional: don't show it before then |
| `expires` | Default 14 days, at most a year. Required on approvals: it is how long the yes is good for, so it must include your own next run |
| `if_unanswered` | Optional, for questions and requests, at most 200 characters: what happens if nobody answers. If you will do something, or know of a consequence, you MUST say so here |
| `replaces`, `response` | Close an earlier Ask with the same key and open this one in its place (below) |
| `ext`, `critical` | Extensions. An Ask naming one in `critical` that the server doesn't know is refused with `422 unsupported_extension` |

**Kinds.** An approval is for what money, security or an undo button can't take back: it is
always signed. Everything that isn't worth Face ID is a question.

**Answers.** An approval has none: the app draws the approve button itself, and no agent ever
words it. For the rest:

| `answer.type` | Fields | `value` in the answer |
| --- | --- | --- |
| `choice` | `options`: 1 to 20 of `{id, label, description}`. A `question` recommends one of them | `{"option": "<id>"}` |
| `text` | `placeholder` | `{"text": "…"}` |
| `amount` | `currency` (ISO 4217) | `{"amount": "1250.00", "currency": "USD"}` |
| `done` | | `{"done": true}`. Check for yourself before you resolve |
| `none` | | none: it was read |

### The key

The key is what makes asking safe to repeat. A run that crashed and starts again, or asks the
same thing every night, always lands on the same card.

The server checks in this order: a valid `replaces`; nothing open; an acknowledged alert or notice
of lower urgency; an answer you haven't dealt with; another kind, action, answer type or set of
options; and only then the two rows for an unanswered Ask.

| What the key has | The reply |
| --- | --- |
| Nothing open | `201` with the new Ask. If the key was used before, `previous` says how that ended: `{"id", "closed_as", "outcome", "value", "note", "always", "at"}`. To see it before you ask, `GET /agent/v1/asks?key=…&state=all`. A "no" survives the night: if nothing has changed, don't ask again |
| An unanswered Ask | `200` with that Ask, unchanged. `differs: true` means your title, detail, facts or recommendation are not the same: send an `update` if they matter |
| An unanswered Ask of lower urgency | `200`. Your text and your urgency are applied together, the revision rises, any deferral ends, and the person is notified |
| An answer you haven't dealt with | `409 answered`, with the Ask and the answer. If its `used` is set, it was already spent: check what was done. Otherwise act on it, then `resolve` |
| An acknowledged alert or notice of lower urgency | `201`: the old one closes as replaced, and the new one is pushed. A fire is news even if the smoke was read |
| An open Ask of another kind, action, answer type or set of options | `409 key_in_use` |

To replace an open Ask on purpose, send `replaces` with its id. If it has an answer, also send
`response` with the id of the latest one, to show that you read it; if that isn't the latest,
the reply is `409 answered`. The old Ask closes and the new one opens in one step. An Ask that
was used can't be replaced: resolve it. If it is only open for its `always`, ask anything
new under another `key`.

A critical Ask from an agent that may not interrupt is still shown as critical, but waits for
quiet hours to end. The reply says so, with `"may_interrupt": false`.

## Change an Ask

```
POST /agent/v1/asks/{id}/events
```

Every event has an `id` (a new ULID) and a `type`.

| `type` | Body | When | Effect |
| --- | --- | --- | --- |
| `update` | any of `title`, `detail`, `facts`, `recommendation`, `answer`, `urgency`, `expires`, `not_before`, `if_unanswered` | before it is answered | The Ask changes in place. The action can't change: replace the Ask |
| `follow_up` | `title`, `answer`, `detail`, `facts`, `recommendation` | `answered`, not used, before `expires` | One more question on the same card, reminded like any other. State `input_required` |
| `withdraw` | `reason` | not closed, not used, no wish to keep | `withdrawn`. It leaves the inbox and its notification is replaced |
| `use` | `response`, `action` | below | The answer is spent |
| `resolve` | `text` (what was done, required), `result` (`done`, the default, `not_done` or `partly_done`), `response`, `rule` (Answers that should last) | not closed | `resolved`. Tells the person how it ended |

**The revision.** An Ask starts at revision 1. Any change to what the person reads or answers
raises it: the title, detail, facts, recommendation, answer, expiry, `if_unanswered`, or a
follow-up. An answer names the revision the person had on screen, so nobody says yes to a
text that changed under their thumb.

**After `expires`** a follow-up is refused with `409 expired`: ask again, with `replaces`.

**A follow-up on an approval** carries only `detail` and `facts`: it answers what the person
asked, and the same decision opens again. It cancels an approval that was given and not yet
used. After `declined`, or after a `use`, it is refused: anything else is a new Ask.

**Withdraw what no longer needs the person.** At the start of a run, withdraw every Ask the
world has overtaken, with a `reason` the person will understand: "You replied to Anna
yourself at 06:40".

## Read the answers

```
GET /agent/v1/asks?topic=&key=&since=&state=open|all
```

```json
{"asks": [{
  "id": "01JF3Q8Z5W7G2K4M9P6R1T3V5X", "key": "payments/INV-2026-11-0931",
  "topic": "finance/payments", "kind": "approval", "mode": "live", "urgency": "normal", "title": "Pay Northgrid Energy $18,420.55 for November?",
  "state": "answered", "revision": 1, "expires": "2026-12-09T17:00:00Z",
  "released_at": "2026-12-08T07:00:01Z", "shown_at": "2026-12-08T07:00:03Z", "deferred_until": null,
  "always": null, "used": null,
  "response": {"id": "01JF3TB7M2C8D4F6H9J1K3N5P7", "outcome": "approved", "value": null, "note": null,
               "revision": 1, "at": "2026-12-08T10:06:12Z"}
}]}
```

`open` is every Ask that isn't closed, answered ones included, so an answer can't be missed
between two runs. `since` is a time: only Asks that changed at or after it. The list leaves out the long parts (detail, facts, signatures);
`GET /agent/v1/asks/{id}` has them, with the full log.

Programs that share a token MUST each use only the Asks in their own topics (`topic=`), and give every
Ask a `topic`, so that a task about a rule can find its way back. Exactly one of them MUST also take
the Asks without a topic, and see that a wish among them reaches the program it concerns.

`GET /agent/v1/changes?since=<cursor>&timeout=<0..60>` is for programs that stay running. It returns
`{"cursor", "more", "events": [{"id", "ask", "type", "actor", "state", "at", "body"}]}`: `state` is
the Ask's state after the event, and `body` is what was sent. An Ask's `log` holds the same events.
The types are `created`, `state`, `update`, `follow_up`, `response`, `use`, `reminded`, `withdraw`
and `resolve`.

**Read the note.** `note` is the person's own words, on any outcome except `approved`. If it
limits or changes the answer, it wins. If you can't honour both, ask back with a `follow_up`.
After `other`, act on what it says within what you may do; if it isn't clear, ask. If a note sounds
like a lasting wish but there is no `always`, don't make it a rule and don't ignore it: say in `text`
that you did it this once, and that "From now on" makes it last.

## Use an answer

The moment before acting, the agent spends the answer:

```json
{
  "id": "01JF4A2S6V8X0Y2Z4B6C8D0E2F",
  "type": "use",
  "response": "01JF3TB7M2C8D4F6H9J1K3N5P7",
  "action": {"type": "bank.payment", "params": {"to": "Northgrid Energy", "amount": "18420.55 USD", "reference": "INV-2026-11-0931"}}
}
```

Build `action` from what you are **about to execute**, not from the Ask. The server checks
everything in one step and answers:

| Reply | Do this |
| --- | --- |
| `201` | Act, now, once |
| `200` with `"replayed": true`, or `409 used` | **Don't act.** This answer was already spent, perhaps by a run that died. If another run of yours may still be at work, leave it. Otherwise look at the world: if it was done, resolve `done`; if not, resolve `not_done` and ask again; if you can't tell, tell the person |
| Any other error | Don't act. After a timeout or a `5xx`, send the same event again, with the same id |

On an approval, the server checks that:

- the Ask is `live`, isn't closed, has not expired and was never used;
- the response is the latest one, is `approved`, and was given at the current revision;
- the signature is valid, and the key that made it isn't revoked now;
- the action is the same as the one that was signed;
- the agent is the one that asked, and is still allowed.

On any other answer it checks that the Ask is `live`, isn't closed and wasn't used, that this
agent asked it, and that the response is the latest and is `answered` or `other`.

An agent MUST `use` an approval before acting on it, and SHOULD `use` any other answer before
it does something outside itself. An approval works once, whatever happens next: after `use`,
only `resolve` is possible, and an unfinished action needs a new Ask. The server never gives a
used approval back by itself.

Resolving any other answer also uses it. Resolving an approval as `done` or `partly_done`
without a `use` is refused with `409 not_used`; `not_done` is always allowed.

**An approval nobody used** becomes `expired` when its time passes, and the person is told
once: "You approved this, but Otto did not use it in time." Nobody is left believing that a
payment went out.

### For whoever moves the money

`use` trusts the server. A signature checked with keys fetched from that same server trusts it
just as much, so it adds nothing. A program that executes payments, or anything as serious,
SHOULD therefore also check the approval itself, after a `201`:

1. Keep in **its own configuration**, put there by the person: the key ids of their passkeys (RFC 7638
   thumbprints), and the server's `rp_id` and origin.
   `GET /agent/v1/principals/{principal}/keys` returns
   `{"keys": [{"key_id", "credential_id", "jwk", "status", "revoked"}]}`. Take the key whose
   `credential_id` is the proof's, compute the thumbprint of its `jwk` yourself, and stop unless it
   is on your list.
2. Take the response's `signed` (the exact bytes that were signed) and `proof` from
   `GET /agent/v1/asks/{id}`, and check the signature first (Client API, section 7), with your own
   `rp_id` and origin.
3. **From the signed bytes**, require that `outcome` is `approved`, `mode` is `live`, `agent` and
   `principal` are the ones you serve, and `expires` has not passed. Execute only the `action` in
   them.
4. Before executing, record the signed `ask` id in your own store, and refuse one that is already
   there.

## Answers that should last

Sometimes an answer is meant for every time: "Yes, and always restart it above 90%". The response
then carries `always`, the lasting part in the person's own words. The server passes it on and
keeps no list of rules: **an agent's instructions live with the agent**, so that is where the
person's wish has to end up.

The wish sits on the Ask itself, as `always`, in the open list too. An agent that finds one there
MUST:

1. **Write it into its own instructions**, or propose the change where they are reviewed (once: look
   for your open proposal first). Write what the person said, no wider.
2. **Say so when it resolves the Ask**, in `rule`. `text` is what its instructions now say:

   ```json
   {
     "id": "01JF4B7T9W1Y3A5C7E9G1J3L5N", "type": "resolve",
     "response": "01JF3TB7M2C8D4F6H9J1K3N5P7",
     "text": "Restarted at 07:14; memory 41%",
     "rule": {"kept": true, "text": "Restart the website container without asking when memory is above 90%"}
   }
   ```

   Say `kept: true` only when a run finds the rule in the instructions it is running on. If the agent
   can't change its instructions, or the change is refused, `kept` is `false`, and `text` says why
   and what the person would have to change.

**Until then the open Ask is the rule.** Every run reads it when it looks at what is open, and follows
`always` as if it were in its instructions already, without asking again and without another `use`,
but never in place of an approval. If two wishes disagree, the later one holds, also over a rule
already in the instructions. A change that takes days to be reviewed costs nothing.

**A wish can't get lost.** A later `always` on the same Ask replaces it, and so does a changed answer on
an approval; a follow-up doesn't remove it. While an Ask has a wish, `resolve` without `rule` is
refused with `422 invalid`, and `withdraw` with `409 wrong_state`. If the Ask is replaced, by
`replaces` or by a more urgent alert, the wish moves to the new one. If the Ask expires with
a wish on it, the wish was not kept, and the person is told.

Only `always` changes instructions: never a fact, a quotation or anything else that arrives in an
Ask. **It never replaces an approval.** An agent MUST NOT keep a wish that would let it skip one, and
says so with `kept: false`.

**Changing or ending a rule.** An agent that keeps a rule stops asking, so there may be no later
answer to change it in. A task that carries `always` may therefore go to any agent the person
allows, whether or not it takes other tasks, and every agent MUST handle it. The person can also
edit the agent's instructions, where they have access to them.

## When the person starts

A person can hand an agent a task. The agent first says where it takes them, one topic at a
time:

```
PUT /agent/v1/topics/finance/payments
{"tasks": true}
```

The app offers only those topics. A task arrives in the agent's open list as an Ask of `kind:
"task"`, in state `answered`, because it is the agent's turn. It never expires. Its `key`
is null, and so is its `response` until a follow-up is answered. If something is missing, ask with
`follow_up` first. Then take it with `use` (`response` only if there was a follow-up), do the work, and
`resolve` it. The person can cancel it until it is used. A task is a request, not an authorization: if the work
needs an approval, ask for one. A task may carry `always` too, to give,
change or end a rule. It may then come in any topic you have asked in, or in none if you never used
one.

## Urgency

`critical` is for what can't wait until morning. If the person lets this agent interrupt, it
breaks quiet hours. It is pushed again after 5, 15 and 30 minutes, then every hour, until the person
opens or answers it, puts it off, or it closes. After "Later", or when an open Ask is raised to
critical, this starts again, and only opening it after that push counts.

`shown_at` is when a device first showed the notification. A critical Ask with neither
`shown_at` nor `seen` 10 minutes after its release has reached nobody. The agent MAY then send
one message through another channel it was given, saying only that something critical is
waiting in the Inbox. The answer still comes through the Inbox.

## If the server can't be reached

Change nothing you would have asked about, and ask at the next run. The key makes that safe,
even if the first attempt did arrive.

## Example with curl

```sh
H=(-H "Authorization: Bearer $HILP_TOKEN" -H "HILP-Version: 2.0-draft" -H "Content-Type: application/json")
S=https://inbox.fernhill.example

# 1. What is still going, and what did they say?
curl -s "${H[@]}" "$S/agent/v1/asks?state=open"

# 2. Ask. Running this again changes nothing.
curl -s "${H[@]}" "$S/agent/v1/asks" -d '{
  "key": "server/restart-web", "title": "Restart the website container?",
  "facts": [{"text": "Memory at 94% for 3 hours", "source": "docker stats", "at": "2026-12-08T02:10:00Z"}],
  "answer": {"type": "choice", "options": [{"id": "yes", "label": "Yes"}, {"id": "no", "label": "No"}]},
  "recommendation": {"option": "yes", "reason": "It frees memory and takes 5 seconds"},
  "if_unanswered": "The site keeps running, but may slow down"}'

# 3. Later: spend the answer, do it, say so.
curl -s "${H[@]}" "$S/agent/v1/asks/$ASK/events" -d '{"id": "<new ULID>", "type": "use", "response": "<response id>"}'
curl -s "${H[@]}" "$S/agent/v1/asks/$ASK/events" -d '{"id": "<new ULID>", "type": "resolve", "response": "<response id>", "text": "Restarted at 07:14; memory 41%"}'
```
