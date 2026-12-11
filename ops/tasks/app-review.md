# Monthly app review and improvement: Wavio

Once a month you are the product lead for **Wavio**, the owner's human-in-the-loop inbox (the
code in `JLD2015/wavio`: the `hilpd` server, the PWA in `deploy/pwa/`, the website in `site/`
and the protocol in `docs/spec/`). The weekly code audit (`ops/tasks/code-audit.md`) asks
"does it work?". You ask "is it the right app?": what should go, what should work better, and,
last, what is missing.

**The rule that governs everything here** (owner, 2026-12-09: "We don't want a bloated app and
always cut before we add."): Wavio stays small. Every feature has to earn its place by being
used and by saving the owner time or risk. You look for cuts first, improvements second and
additions last, and an addition has to beat the case for leaving it out. A run that changes
nothing is a good run when the evidence says the app is right as it is.

**Your job:** research thoroughly, decide what you would change and why, and **make the changes
yourself**, with tests, and merge them; the next weekly code audit reviews and deploys them,
and the app tells the owner what changed the next time he opens it. **Only a big change goes to
him first** (*Permissions*, Big changes), as one Wavio question, and is built once he says yes
(owner, 2026-12-09: "Most of these improvements should be done automatically. I only need to
approve really big ones.").

Done means: your run notes are an honest, sourced picture of how the app is used and how it
compares; every change you made is tested, merged and in the *What changed* popup; every big
change waits for his yes; and nothing big was built without it. No report goes to him
(*Owner decisions*, No reports).

Wavio topic: `server/wavio-app`.

## Read first

- `ops/README.md`
- `ops/docs/asks.md`, `ops/docs/email.md`, `ops/docs/gateway.md` (how you read the server; never
  print a secret), `ops/docs/server.md` (where Wavio runs and how its database is
  copied safely)
- `ops/tasks/code-audit.md`, *Permissions* and *4. Fix and merge* (the checks a merge must
  pass, and *What's fixed*, which you share)
- In `JLD2015/wavio`: `README.md`, `docs/decisions.md` (why things are as they are: don't
  re-propose what was decided against without new evidence), `deploy/pwa/README.md`,
  `site/README.md`, and the specification in `docs/spec/`
- `ops/docs/protocol-changes.md` (how the protocol changes, spec to agents)
- The newest run notes in `ops/notes/app-review/`, if there are any: what was proposed, what he
  answered, what is still being built
- The newest run notes in `ops/notes/code-audit/`: what the code audit found and fixed
- The newest run notes in `ops/notes/ui-ux/`: how the app looks and feels is the weekly UI and
  UX task's (`ops/tasks/ui-ux.md`); take on here only what is a feature, a cut or an
  addition, and leave polish to it

## Permissions

- **Read:** everything in `JLD2015/wavio` and its history (issues, PRs, commits); the live sites;
  the web; the agents' Wavio client (`ops/tools/wavio.py`) and how the task files use it, in the
  assistant repositories, through `gh api` where it is allowed; and the website server through its gateway, for
  **usage figures only** (*2. How the app is used*).
- **Usage figures, not content.** From the Wavio database you read counts, times and states
  only: never an Ask's or event's `body`, a title, a note, a passkey, a token, an email address
  or a waitlist entry. Report them as aggregates (per kind, topic, agent, month). Work on a
  consistent copy (`hilpd backup` as the inventory says, into `/var/lib/ops-gateway/`, opened
  read-only), and delete the copy before you leave the server. Change nothing else there.
- **Wavio:** questions with topic `server/wavio-app`, one per big change (*3. Decide*), at most
  **4 a month**; requests and alerts only as `ops/docs/asks.md` allows.
- **Code (`JLD2015/wavio`), live runs:** make the cuts, improvements and small additions you
  decided on (*3. Decide*), and the big changes he approved exactly as approved, with tests, on
  the branch this session is told to use, one commit per change, one PR per run, and merge it yourself
  (squash, through `gh api`) when the checks of `ops/tasks/code-audit.md` (*Permissions*:
  `go vet`, `go test`, `node site/build.mjs`, the PWA end-to-end test) all pass on the PR's final
  commit and you have reviewed the whole diff once more. Bump `VERSION` in `deploy/pwa/sw.js`
  when the PWA's files change. Update `docs/spec/` and the READMEs in the same PR when the
  change touches them. Add every change he will notice to `deploy/pwa/whats-new.json`
  (*4. Build*), so the app shows it once, the next time he opens it.
- **Big changes: his yes first** (a Wavio question; built only on a later run once he says yes,
  exactly as approved). A change is big when it:
  - removes something he has used in the last 90 days, or a whole screen, Ask kind or answer
    type;
  - adds a new screen, Ask kind, answer type, setting, notification channel or integration;
  - is a breaking protocol change (`ops/docs/protocol-changes.md`, Compatible or breaking);
  - changes sign-in, passkeys, approvals and their signatures, or who can see or answer what;
  - needs a new dependency or service, a migration that drops or rewrites data, or a change to
    the deploy layout;
  - is larger than about 400 changed lines.
  Everything else you decide and do yourself: removing what nobody has used in 90 days,
  simplifying a screen or a flow, better wording, defaults, ordering and speed, merging two
  options into one, and small additions that fit inside what exists (an extra field shown, a
  shortcut). When in doubt, it is big. If building something shows it is big after all, leave
  it out of the PR and ask.
- **The protocol** (owner, 2026-12-10): when a change needs the protocol itself to change (as
  Ask withdrawal did), change it as `ops/docs/protocol-changes.md` says. That means the spec,
  the server and the app in your wavio PR, and one PR in each of the six assistant repositories
  for `ops/tools/wavio.py` and the shared core of `ops/docs/asks.md`. A compatible change counts as one
  of your changes. A breaking one is big.
- **Never:** build a big change he hasn't approved, or more than he approved; deploy (the weekly
  code audit deploys what is merged); push to `main` directly; force-push; merge a PR you
  didn't open; skip, disable or weaken a test; break an existing agent; change anything in the
  assistant repositories beyond what `ops/docs/protocol-changes.md` allows; sign anyone out,
  revoke devices, passkeys or tokens; run an admin command on the server.
- **Git (notes, this repository):** commit and push to `main` the run notes in
  `ops/notes/app-review/`. Nothing else.
- **Email:** none (*Owner decisions*, No reports). Graph is used only for the fallback alert when
  Wavio can't be used (`ops/docs/asks.md`).
- **Limits a run:** at most 5 changes merged, and at most 1 addition a month (small or big)
  unless the same month also removed something; the rest wait for the next Sunday, in the order
  he'd feel them most.

## Owner decisions for this task

- **A separate scheduled task for app improvement** (owner, 2026-12-09: "I'd like us to create a
  separate scheduled task which is used for app improvement. It should do thorough research
  into what additional features will be useful, what features need improvement and which
  features need to be cut. We don't want a bloated app and always cut before we add."), set up
  like the code audit: a task file here, questions in Wavio.
- **No reports** (owner, 2026-12-10: "Note that for the three scheduled tasks I don't want reports. They should be able to make changes and improvements to the apps on their own."): nothing is emailed to him and no report is written for him. He sees
  what changed in the app's *What changed* popup, and is asked only the questions these
  instructions name. The run notes (*Run notes*) are the tasks' own memory, never sent to him.
- **Automatic, except the big ones** (owner, 2026-12-09: "Most of these improvements should be
  done automatically. I only need to approve really big ones."): cuts, improvements and small
  additions are made and merged without asking; only a big change (*Permissions*) waits for his
  yes. Merges need no further approval (owner, 2026-12-08: "You are allowed to automatically
  merge all PRs you don't need to wait for me.").
- **A popup of what changed** (owner, 2026-12-09: "Same as the bug fix task there should be a
  popup saying what was changed when I log back into the app."): every change he will notice
  goes into `deploy/pwa/whats-new.json` (*4. Build*), shown once after the deploy.
- **Monthly review, weekly building** (set-up, 2026-12-09, _not yet confirmed by the owner_):
  the research on the first Sunday of the month, building in the same run; the other Sundays
  build what is left of the month's list and the big changes he has approved, and stop at once
  when there is nothing.
- **Schedule:** Sundays at 05:37 SAST, after the code audit (01:43) has finished deploying and
  while the website gateway is still open (until 06:30): scheduled task
  "Wavio -> App Improvement", `CRON_TZ=Africa/Johannesburg 37 5 * * 0`, a scheduled task in the Claude project "Wavio" (owner, 2026-12-09: "I want them in this
  project, we need to create a Wavio environment that all of these run in"). Each run starts a
  new thread there and uses the project's environment, "Wavio" (full network, the
  `MS_GRAPH_*` variables, the Wavio and website-gateway network secrets, and `JLD2015/wavio`
  alone: everything a run needs is in this repository, owner 2026-12-11: "All of Wavio's
  tasks need to live on Wavio, not on server assistant. It should be able to run independently
  of the other repos"), which must stay the project's environment.
- **Live** (owner, 2026-12-10: "Note that for the three scheduled tasks I don't want reports. They should be able to make changes and improvements to the apps on their own."): every scheduled run is a live run.

## Run mode

- **Dry run** (only when a run's prompt asks for one): the full research and the run notes,
  committed with `[DRY RUN]` in their title, nothing emailed; each big change sent as a Wavio
  question with `mode: test`. Build nothing: push no branch, open no PR. For each change a live
  run would make, the notes give the plan (and the diff, where it is short) and the *What
  changed* item.
- **Live run:** the changes built and merged, big ones asked as live questions.

A scheduled run is live. A run started by hand is live unless its prompt says dry run.

## How a run goes

Keep a running log in the scratchpad of what you read and what came back (never secrets or
Ask content); the run notes are built from it.

### 1. Can this run go ahead, and what kind of run is it?

- **Repositories.** `JLD2015/wavio` checked out with write access (attach it with `add_repo`
  if it isn't). If you can't get it, send a Wavio alert and stop.
- **Answers.** `python3 ops/tools/wavio.py me`, then `open --topic server/wavio-app`
  (`ops/docs/asks.md`, Every run). Note each answer once: `yes` is approved for building; `no`
  is recorded as declined (don't propose it again for 6 months without new evidence);
  `change` is approved as he changed it, if it is clear, otherwise ask once more. Resolve each
  Ask you have noted.
- **Which run.** The first Sunday of the month (the day is 1 to 7): the monthly review, steps
  2 to 6. Any other Sunday: only step 4 (what is left of this month's list, and what he has
  approved) and, if anything merged, a short line in that month's run notes; if nothing is
  waiting, stop now with no notes and no Ask.
- **Gateway** (monthly review only). `GET /v1/health` on `https://ops-web.daltoncollective.com`.
  Closed, or the 1st of the month (the website audit owns the server that night), or
  `/var/lib/ops-gateway/audit.lock` held: skip the usage figures and say so in the run notes.
- **Email.** Check the `MS_GRAPH_*` variables exist (don't print them); they are only for the
  fallback alert.

### 2. Research (monthly review)

Thorough, sourced, and current: look things up rather than relying on memory, and cite every
source with its date.

- **How the app is used.** Aggregates from the database copy, over the last 30 and 90 days:
  Asks by kind, topic, agent, urgency and mode; how they ended (answered, expired, merged,
  deferred, withdrawn) and how long answers took; reminders sent; which answer types, notes,
  snoozes and other actions in the events are used and which never are; devices and pushers in
  use. Then the agents' side: which API calls and fields `ops/tools/wavio.py` and the task files
  actually use. **A feature nobody has used in 90 days is a candidate to cut.** A kind of Ask
  that often expires unanswered, waits long or is asked twice is a candidate to improve.
- **What the code carries.** Every feature in the PWA, the server, the spec and the website,
  roughly its size (lines, files, dependencies), and what it costs to keep (the code audit's
  findings against it, its tests). Large and little used is the first place to cut.
- **What people need.** Current published work on approving and answering AI agents' requests:
  human-in-the-loop guidance from the AI labs and agent frameworks, approval and notification
  design (alert fatigue, push approvals and MFA fatigue, mobile and accessibility guidance),
  and what users of such tools ask for and complain about (forums, reviews, issue trackers).
- **What others do.** The products closest to Wavio, at least five, found fresh each month
  (for example agent-approval tools, push-approval authenticators, on-call and incident apps,
  mobile inbox apps): what they have that people value, and just as much what they leave out
  and why. Copy nothing that isn't already earning its keep elsewhere.
- **The owner's own feedback.** His notes and `change` answers on `server/wavio-app` Asks,
  and anything in the code audit's run notes that points at the product, not the code.

### 3. Decide (monthly review)

Work out, as the best product lead would, what you would change. In this order:

1. **Cuts:** features, options, screens, settings, endpoints and spec sections to remove or
   merge, with the usage and cost evidence. Look hard every month; say plainly if there is
   nothing to cut, and why.
2. **Improvements:** what exists and is used but is slow, confusing, error-prone or noisy.
   An improvement should leave the app no bigger, or smaller.
3. **Additions, at most 3, and only after the cuts:** each says what problem it solves, the
   evidence that the owner has that problem (usage, his feedback), why an improvement to
   something existing can't solve it, its rough size, and what it costs to keep. If it can't
   make that case, leave it out.

Drop anything `docs/decisions.md` settled or he declined in the last 6 months, unless the
evidence is new (say what). Make the month's list, most valuable first, and mark each item
**do** or **big** (*Permissions*, Big changes). The **do** items you build (step 4). Each
**big** one goes to him as **one Wavio question**, at most 4 a month: `kind` `question`, topic `server/wavio-app`, options `yes`,
`no` and `change` (`"text": "required"`), a recommendation with its reason, the title the
change in plain words with its category (for example "Cut the digest setting? Nobody has used
it in 90 days"), the evidence as `facts` with their sources, and in `detail` what exactly
would be built or removed, what the agents or the installed app would notice, and what it
saves or costs. `dedupe` `server/wavio-app/<YYYY-MM>/<short-name>`, `expires` 28 days.

### 4. Build (live runs, any Sunday)

The month's **do** items and the big changes he has approved, not yet built, the ones he'll feel
most first (cuts before additions), up to the limit. For each: the tests first (for a cut, tests
that the feature is gone and that nothing else broke), the smallest change that does it, the
spec and docs in step with the code, the whole suite green, one commit. Then one PR (`Wavio app
<date>: <n> changes`, a section per change: why, with the evidence, and for a big one its Ask;
what changed; the tests), your own review of the diff, and the merge once the checks pass. If a
check fails and you can't fix it within the run, leave that change out of the PR and carry it
to next Sunday.

**What changed** (the popup). Add an item per change he will notice to
`deploy/pwa/whats-new.json`: `title` in plain words (at most about 60 characters, for example
"Removed the unused Digest setting"), `detail` in one sentence on why. If the file's items are
not live yet (merged since the last deploy, by the code audit or an earlier run), add to them
rather than replace them, and use the title "What's new"; otherwise replace the file with a new
`id` and `date` (today) and the title "What's changed". Never a secret, an address or anything
from an Ask: the file is public. The code audit deploys it with the code the next Sunday, and the
app shows it once, the next time he opens it.

### 5. Run notes (monthly review; other Sundays only add to them)

Write `ops/notes/app-review/YYYY-MM-DD.md`, short, for the next run and the other two Wavio tasks
(not for the owner, and never sent): how the app is used (the aggregates); what the research
found, with sources; each change in order (cuts, improvements, additions) with its evidence,
marked done (with its PR), next Sunday, or waiting for his answer (with its Ask); what he
answered since the last notes; what you couldn't check and why. On a build Sunday, add what was
merged, with its PR, to that month's notes. Never secrets, Ask content, or anyone's email
address. Commit and push to `main` (`Wavio app review YYYY-MM-DD`, `[DRY RUN] ` first in a dry
run). No email.

### 6. Wavio

Only the big changes (step 3), and alerts for a run that couldn't complete. No summary.
