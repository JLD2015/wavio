# What changes in HILP 2.0

HILP 2.0 keeps what works: one durable Ask for each matter, a log that only grows, answers read
later by a run that keeps nothing open, and an Inbox that is the person's own. It has fewer
parts than 2027-01, and is stricter where it counts. Its text is about as long, because it says more
about what to do when something goes wrong.

> **Status: draft.** No server, app or agent speaks 2.0 yet, Wavio's included. Wavio runs
> [2027-01](../README.md).

## Approvals

| 2027-01 | 2.0 | Why |
| --- | --- | --- |
| The agent writes the options, and one of them means yes | The app draws the approve button. `approved` is an outcome of its own | A button worded by whoever asks for the authority can say one thing and mean another |
| An approval may be signed, or not | Always signed. What isn't worth Face ID is a question | One rule, no levels to choose wrongly |
| "Approve", with a note, is still a yes | Words withhold the yes: `other`, sent back as a change | "Yes, but from the other account" isn't a yes to what was on the screen |
| The agent remembers that an approval was used | The server spends it, once, in one step: `use` | A run that crashed must not pay twice |
| A digest of the action is signed | Everything on the screen is signed, action and text, as the exact bytes | What was read is what was agreed to, and nothing has to be rebuilt to check it |
| An approval nobody used stays "answered" | It becomes `expired`, and the person is told | Nobody is left believing it was done |
| An answer is final | It can be changed, or cancelled, until it is used | People change their minds |

## Asking and answering

| 2027-01 | 2.0 | Why |
| --- | --- | --- |
| The agent makes an id and must keep it; an optional `dedupe` merges Asks, across agents too | A required `key`, the agent's own | A repeat finds the card that is there, and one agent never speaks for another |
| Every Ask states its version, id, agent, person, kind, answer and expiry | Two fields are enough: `key` and `title` | Asking has to be easier than guessing |
| Agents follow a change feed with a cursor | `GET /agent/v1/asks?state=open` | Nothing to store, and nothing to miss between two runs |
| Ten answer types | `choice`, `text`, `amount`, `done`, `none`, and always the person's own words | The others were hardly needed, and words do the rest |
| Free text hides inside the value | `note` and `other` | An agent can tell an answer from a remark |
| `declined` means "will not answer" | "No, don't do it; drop it" | A "no" has to mean no |
| Nothing says that an Ask changed while it was open | `revision`, and `409 changed` | Nobody agrees to a text that moved |
| Standing rules are kept by the server, and agents look them up before asking | `always`: the lasting answer goes to the agent that asked, which writes it into its own instructions and says so | An agent should have one set of instructions, in one place |
| Nobody says what silence means | `if_unanswered` | Silence should be a choice too |

## Attention

- **Later** comes back at the time the person chose, and reminders carry on.
- **Shown, not just sent.** A phone confirms that it showed a notification (`shown_at`), so a phone
  that went quiet is noticed.
- **A critical Ask repeats** after 5, 15 and 30 minutes and then hourly, until somebody sees it.
- **Who may interrupt** is one switch for each agent, and it belongs to the person.

## The person can start

A person can hand an agent a task, in the topics where that agent takes them. It is the same
card, the other way round. It never authorizes anything that needs an approval.

## What goes

Standing rules on the server and their list in the app, merging the Asks of different agents,
`low` urgency, `escalate_after`, the `breakthrough` and offline-alert settings, `assurance` levels, action digests made by agents, delegated answers, the
`submitted` state, the push gateway API and UnifiedPush. Device keys for native apps move to an
[annex](client-api.md#annex-device-keys-not-implemented) that nothing implements.

## Moving over

1. A server speaks both versions, and discovery lists both.
2. The app moves next, then agents, one at a time.
3. Each Ask keeps the version it was made under. An approval that is open in 2027-01 is finished
   and signed the 2027-01 way; the Ask view says which (`made_under`).
4. An agent moves when it has no open 2027-01 approval, or withdraws it and asks again. A
   2027-01 `dedupe` counts as its `key`. If several open Asks share one, the most urgent holds it.
5. A 2027-01 agent reads a `note` as `value.text`, and `other` as an answer of `{"text"}` alone.
6. Standing rules move by hand. Before an agent moves to 2.0, the rules it still needs are copied from
   `GET /agent/v1/policies` into its instructions. Agents still on 2027-01 read their rules as
   before, and the app keeps the old list until 2027-01 is retired, so that they can be ended. An Ask
   made under 2027-01 takes no new rule, and the app offers no tasks for an agent that hasn't moved.
   The saved rules are deleted with the old code.
7. `always` ships no earlier than tasks, because a task is how a rule is ended.
8. A target date for retiring 2027-01 is set when 2.0 ships. It goes when no agent uses it and the
   server's owner agrees. After that, 2.0 only gains things for at least twelve
   months: nothing in it is removed or changes its meaning.

## Not settled yet

- **The version string.** It will be a date. `2.0-draft` holds its place.
- **Test vectors**, failing cases included, come with the final text. Don't treat a signature
  check as finished without them.
- **Small names.** A few error codes, addresses and field names here may still change.
- **After 2.0**, as additions: headings, lists and tables in `detail`, one attachment, and a door
  for agents that speak MCP.

## What stays out

A cap on questions, approving several things at once, approval by timeout, chat, and bridges to
Slack or email. Each makes it easier to say yes without meaning it.
