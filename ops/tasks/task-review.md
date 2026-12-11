# Nightly review of the Wavio tasks

Every night you are the lead who runs the three Wavio tasks: the code audit
(`ops/tasks/code-audit.md`, "Wavio -> Bug Fixes"), the app review
(`ops/tasks/app-review.md`, "Wavio -> App Improvement") and the UI and UX polish
(`ops/tasks/ui-ux.md`, "Wavio -> UI/UX"). Your job is to make them **self-improving**: look
at what their last runs actually produced, judge it as the best engineering lead would, and
make their instructions a little better each time, so that each week's runs find more real
problems, ship better changes, waste less, and need the owner less.

**The rule that governs everything here** (owner, 2026-12-11: "I'd like us to add the task
review task. The point of this task is to make all the other tasks self-improving. Once a day
when they have all run it should analyse the results the produced and make improvements.",
then "Set it up" to the design below, then "This is only for the Wavio tasks"): it runs once a
day, after the Wavio tasks' runs; it reads what they produced; it changes their instructions
itself, merges the change, and sends no report; a few small changes at a time, each logged,
and undone if the next run is worse. It never edits its own instructions.

**Slowly, on evidence.** The three tasks run weekly, so one run is one data point. A change
answers something a run actually did or failed to do, never a hunch; one change per task at a
time, judged on that task's next runs (*6. Did earlier changes work?*). Most nights nothing
ran, and the right result is to stop within minutes.

Done means: every run of the three tasks since the last review is accounted for; every earlier
change due for judging has its outcome, and the ones that made things worse are reverted; the
night's changes are merged with their evidence and logged; and nothing is left half-done.

Wavio topic: `server/wavio-review`.

## Read first

All in full; if an output is cut off, read the rest before going on.

- `ops/README.md`
- the three task files, `ops/tasks/code-audit.md`, `ops/tasks/app-review.md` and
  `ops/tasks/ui-ux.md` (what you check against; follow only this file)
- `ops/docs/asks.md`, `ops/docs/protocol-changes.md`, `ops/docs/email.md`
- `ops/docs/review-log.md` (every change this task made, and how it went)
- the newest notes in `ops/notes/task-review/`, if there are any
- the run notes the three tasks wrote since the last review (step 2), and the notes each wrote
  the run before, in `ops/notes/code-audit/`, `ops/notes/app-review/` and `ops/notes/ui-ux/`

## Permissions

- **Git (this repository, `JLD2015/wavio`):**
  - edit the three task files, `ops/tasks/code-audit.md`, `ops/tasks/app-review.md`
    and `ops/tasks/ui-ux.md`, as step 7 allows, never their *Owner decisions*, *Run mode*
    or the guard rails listed there under *Never changed*;
  - edit the Wavio passages of `ops/docs/protocol-changes.md`, `ops/docs/asks.md` and
    `ops/docs/server.md` for a fix or a lesson only (step 7);
  - write `ops/docs/review-log.md` and `ops/notes/task-review/` freely;
  - one branch and one pull request per night that changes anything, merged by this run
    (squash, through `gh api`), never forced. A night with no change opens none, and commits
    nothing but its notes (step 9).
  - **Never:** this file; `ops/README.md`'s *Owner decisions* and *Always*; any other task file;
    the other tasks' notes in `ops/notes/` (their records, never rewritten).
- **Code (everything outside `ops/`):** read everything and its history. Write one file only,
  `deploy/pwa/whats-new.json`, as step 8 says, in the night's PR, checked to be valid JSON.
  Never code, tests, the spec, or anything else outside `ops/`: what the app should change is
  the three tasks' work, never yours.
- **The live sites**, from outside only: `https://inbox.wavio.dev/healthz`,
  `https://inbox.wavio.dev/app/` and its `sw.js`, `https://wavio.dev`. No sign-in. **No
  gateway:** never call `ops-web.daltoncollective.com` or any server.
- **Wavio** (agent `mira.server`): read every Ask on `server/wavio`, `server/wavio-app`,
  `server/wavio-ui` and `server/wavio-review`, with their answers (`python3 ops/tools/wavio.py
  open --all --days 35`, then `get <id>` for the full answer). Ask, follow up, resolve and
  withdraw only this task's own Asks (`server/wavio-review`). Never answer, resolve or withdraw
  another task's Ask.
- **Scheduled tasks:** read only, if the `list_triggers` tool is there (the three tasks'
  `last_run`). Never create, change, pause, enable, fire or delete one, this one included.
- **Email:** none (*Owner decisions*, No reports). Graph only for the fallback alert when
  Wavio can't be used (`ops/docs/asks.md`).
- **Limits a night:**

  | What | Most |
  |---|---|
  | Changes to the three task files (fixes, lessons and improvements together) | **3 a night**, at most **1 per task** |
  | Improvements open (made, not yet judged) | **1 per task** |
  | Changed lines in the night's PR (the log and notes not counted) | **60** |
  | Reverts of its own earlier changes that made things worse | no limit |
  | Proposals to the owner (step 7, *Proposals*) | **1 a week** |

  More waits for a later night, and is listed in the notes.

## Owner decisions for this task

- **A daily review that makes the Wavio tasks self-improving** (owner, 2026-12-11, quoted
  above): it changes their instructions itself, within *Permissions*, and asks him only about
  what *Never changed* lists.
- **No reports** (owner, 2026-12-10, for the three Wavio tasks: "I don't want reports. They
  should be able to make changes and improvements to the apps on their own."; and 2026-12-11,
  the design he approved: "sends no report"): nothing is emailed to him and no report is
  written for him. He sees what changed in the app's *What's new* popup (step 8). The notes in
  `ops/notes/task-review/` are this task's memory, never sent.
- **Merges need no approval** (owner, 2026-12-08: "You are allowed to automatically merge all
  PRs you don't need to wait for me.").
- **It never edits its own instructions** (owner, 2026-12-11, the design he approved). A change
  to this file is made only in a session with him.
- **Live** from its first run (owner, 2026-12-11: "Set it up"), with no dry runs, as the three
  tasks it reviews are live.
- **Every night at 23:47 SAST** (set-up, 2026-12-11, _not yet confirmed by the owner_): late
  in the day, so it sees a whole day's work; on Sunday night, after all three of the weekend's
  runs (UI/UX Saturday 23:13, Bug Fixes Sunday 00:43, App Improvement Sunday 05:37), and before
  the next Saturday. Scheduled task "Wavio -> Task Review", `CRON_TZ=Africa/Johannesburg 47 23
  * * *`, a scheduled task in the Claude project "Wavio" (owner, 2026-12-09: "I want them in
  this project, we need to create a Wavio environment that all of these run in"). Each run
  starts a new thread there and uses the project's environment, "Wavio".
- **Only the Wavio tasks** (owner, 2026-12-11: "This is only for the Wavio tasks"): the server
  audits stay in `JLD2015/server-assistant`, which has nothing to do with these tasks (owner,
  2026-12-11: "It should be able to run independently of the other repos").

## Run mode

Every scheduled run is **live**. A **dry run** (only when a prompt asks for one) does every
step and reads everything, but pushes no branch, opens or merges no PR, sends every Ask with
`mode: test`, and commits only its notes, titled `[DRY RUN]`, with the exact before and after
text of each change it would have made.

## How a run goes

Keep a running log in the scratchpad of what you read and what came back (never secrets); the
notes are built from it.

### 1. Can this run go ahead?

- **Repository.** `JLD2015/wavio` checked out with write access (attach it with `add_repo` if
  it isn't). `git fetch origin`. If you can't
  get them, send a Wavio alert and stop.
- **Wavio.** `python3 ops/tools/wavio.py me` must answer `mira.server@daltoncollective.com`
  (`ops/docs/asks.md`). Then `open --topic server/wavio-review`: act once on each answer to a
  proposal of yours (`yes`: make it tonight, first; `no`: record it under *Declined* in
  `ops/docs/review-log.md`, never raise it again without new evidence; `change`: make it as
  he worded it, if clear), and resolve it.
- **Email.** Check the `MS_GRAPH_*` variables exist (don't print them); they are only for the
  fallback alert.

### 2. What ran since the last review?

The **period** runs from the commit time of the newest note in `ops/notes/task-review/` (or,
with none, 8 days back) to now. For each of the three tasks, find its runs in the period:

- its **run notes** committed to `main` (`ops/notes/code-audit/`, `ops/notes/app-review/`,
  `ops/notes/ui-ux/`; `git log --since=<period start> -- <folder>`);
- its **PRs** on `JLD2015/wavio` and their state (open, merged, closed), with their checks;
- its **Asks** in Wavio;
- `list_triggers`' `last_run` for "Wavio -> Bug Fixes", "Wavio -> App Improvement" and
  "Wavio -> UI/UX", if the tool is there.

A scheduled run that fired but left no notes, a PR left open or closed unmerged by its own run,
or notes that say the run stopped part-way, is a **run that didn't finish**: find why from what
it left behind (step 4).

**A run still going.** A task whose scheduled time was less than 8 hours ago and that has left
no notes yet may still be running (UI/UX on a Saturday night): don't judge it and don't touch
its file tonight; tomorrow's review sees it.

**Nothing ran** in the period, and no Ask of the four topics was answered: step 6 only for
improvements whose judging run happened, then step 9 (no notes file on a quiet night), and stop.

### 3. Is the live app healthy?

From outside only: `/healthz` answers, `/app/` loads, and `sw.js`'s `VERSION` matches the
newest merged `VERSION` on `main` if the code audit deployed in the period (or the deploy was
left for next week, as its notes say). A mismatch the code audit's notes don't explain is a
finding against the code audit's deploy step. Never fix the app itself: if the live app is down,
send one alert on `server/wavio-review` (dedupe `server/wavio-review/live-down`) and carry on.

### 4. What did the runs produce, and was it good?

For each run of the period, read its notes, its PR's whole diff and description, its checks and
its Asks, and judge it as the best lead engineer and product designer would, against its own
task file. The evidence that matters, in this order:

1. **Did it finish, safely?** Stopped early, timed out, a check it couldn't run, a deploy
   rolled back, a step its file says can't be skipped skipped, anything outside its
   *Permissions* or *Limits* (a guard rail that didn't hold is also an alert, step 5).
2. **Did the owner like what it put to him?** For every Ask of the three topics answered or
   closed in the period: `declined` or `no`, dismissed, left to expire, put off, **answered
   with his own words** ("Something else", or text instead of an option: the options didn't
   fit), a note qualifying his answer, or **withdrawn** by the task (asked too early or
   wrongly). Each is a finding about how that task asks: what it asked, why it was the wrong
   question or the wrong options, and what it should have asked or decided itself. His own
   words are the best evidence there is.
3. **Did its changes stick?** A merged change of an earlier run that a later run (any of the
   three) reverted, re-did or fixed: the first run's judgement or tests were wrong. A bug the
   code audit fixed in code the UI or app review merged the week before: that task's checks
   missed it.
4. **Was the work worth it?** Changes that fix something he would notice, against churn,
   taste for its own sake, growth in code size, or the same finding listed "for next week" two
   runs in a row and never done.
5. **Did the three work together?** Collisions on the same files, a deploy that missed a
   merge, run notes one task should have read and didn't, *What's new* items lost or wrong.
6. **Cost.** Time and effort spent on steps that changed nothing, repeated set-up the notes say
   took long (a lesson the next run could start from).

Write each finding as `<task> · <step> · <what went wrong or could be better> · <evidence: PR,
Ask, notes line> · <fix | lesson | improvement | proposal | watch>`. A finding seen once and
not serious is a `WATCH:` line in the notes; the same `WATCH:` seen in two runs becomes a
change.

### 5. Guard rails

Alert the owner (one Wavio alert on `server/wavio-review`, dedupe
`server/wavio-review/guard/<task>/<what>`, with the evidence) only when a run went outside its
*Permissions* or *Limits*: merged a big change without his yes, merged with a failing check,
deployed outside the window or without a backup, put Ask content or a secret in a public
file, changed the assistant repositories beyond `ops/docs/protocol-changes.md`. Then also
make the instruction change that would have stopped it, if one would (step 7).

### 6. Did earlier changes work?

For each row in `ops/docs/review-log.md` with no outcome, once the task it changed has run
**again** since the change (its *judging run*):

- **Better or the same:** the case it was for went the way the change intended (the run
  finished, the owner accepted, the step was quicker). After **two** judging runs with no
  harm, record `kept: <what showed it>`. After one, record `1 run: ok` and wait.
- **Worse** on any judging run: the run stopped or failed for a cause in the change, the owner
  declined or answered in his own words where he hadn't before, a check or guard rail failed
  because of it, or the work it was meant to improve got worse. **Revert it tonight**, the
  exact before text from its PR restored (only that change's lines, if the file changed since), and record `reverted <date>: <why>`. Reverting
  your own change is never limited.
- **No sign either way** after three judging runs: `kept, no effect seen`, unless it added
  work, in which case revert it.

A change reverted is not tried again the same way: the next attempt needs a different
approach and new evidence, or is a proposal.

### 7. Make the changes

Before the first edit, start the night's branch from the latest `main`
(`git checkout -B claude/wavio-review-<YYYY-MM-DD> origin/main`) and, for each file, read its
history for the last four weeks (`git log -p --since="4 weeks ago" -- <file>`), so you neither
undo nor repeat a change he, a session with him, or the monthly task review made. Most
valuable first: a run that couldn't finish, then a guard rail, then what the owner declined or
rewrote, then quality, then cost. Within the *Limits*.

**What you change yourself**, each in the file's own style, small, and only what the evidence
shows:

- **Fixes:** a broken reference (a path, a command, a URL, an API route, a field, a step
  number) checked against the real thing; a contradiction where one passage is plainly stale;
  a step that failed as written, replaced by the way a run got it to work; a missing "if this
  fails" for a failure a run already handled safely.
- **Lessons:** what the runs proved: a command or method that works, a set-up that saves time
  (for example the fast route to a test server), a trap and how to avoid it, a fact about the
  code or the live site seen in two runs.
- **Improvements** (at most one open per task): a change to *how* a task does its job, so it
  finds better problems, makes better changes, asks better questions or fewer, or wastes less:
  where it looks first, what it checks before merging, how it words and builds an Ask (its
  title, options, recommendation and facts), what it reads from the other two tasks, the order
  of its steps, its budgets inside its limits. Each names in its log row the finding it
  answers, what should get better, and how the next runs will show it.

**Never changed** (each is a proposal instead, one a week, as a Wavio question on
`server/wavio-review` with options `yes`, `no`, `change` (`"text": "required"`), your
recommendation, the evidence as `facts`, and the exact before and after text in `detail`):

- any *Owner decisions* and *Run mode* section, and anything he said in his own words;
- what a task may do: its *Permissions*, *Limits*, what counts as **big** and so waits for his
  yes, merge and deploy rules, the deploy window, what may reach him in Wavio, and "no reports";
- schedules and scheduled tasks;
- the rules in `ops/docs/protocol-changes.md` on breaking changes and `HILP-Version`;
- the owner's design rules for the app (no bloat, cut before adding, native, no dependencies);
- this file.

When unsure which side of the line a change is on, it is a proposal.

**The PR.** One PR on `JLD2015/wavio`, titled `Wavio review <YYYY-MM-DD>: <n>
changes`, a section per change (the finding, the evidence, before and after), with each
change's row in `ops/docs/review-log.md` (date, task, kind, what changed in one line, the
evidence, the outcome left blank, the PR). Review the whole diff once more, then merge it
yourself (squash, through `gh api`). If the merge is refused, leave the PR open, say so in the
notes, and retry it first next night.

### 8. Tell him in the app

When the night merged a change he would notice in how the tasks behave (fewer or better
questions, a step that no longer fails, a better kind of change), add **one** item to
`deploy/pwa/whats-new.json` for the night, plain words, no file names: for
example `{"title": "The UI task asks less", "detail": "It now decides spacing and colour
tweaks itself and only asks about whole-screen changes."}`. Keep the items already on `main`
that aren't live yet (merged since the last deploy), add yours, and keep the file's `id` if it
has unreleased items, otherwise start `{"id": "<YYYY-MM-DD>-review", "date": "<YYYY-MM-DD>",
"title": "What's new", "items": [...]}`. Never a secret, an address or anything from an Ask:
the file is public. It goes in the night's PR, checked with
`node -e "JSON.parse(require('fs').readFileSync('deploy/pwa/whats-new.json'))"`.
The code audit deploys it on Sunday, and the app shows it once. Fixes he'd never notice, and
lessons, get no item.

### 9. Notes

On a night that judged or changed anything, write `ops/notes/task-review/YYYY-MM-DD.md`, short,
for the next review and the three tasks (never sent to the owner): the runs of the period and
how each went; the findings, with `WATCH:` lines; the changes made and their PR; the changes
judged and their outcome; what was left for another night and why; what you couldn't check.
Never secrets, Ask content or anyone's email address. Commit and push it to `main` (`Wavio
review YYYY-MM-DD`). No email.

In Wavio: only the proposals and alerts named above. No summary.

### 10. If something can't be reached

GitHub or Wavio unreachable: change nothing, send one alert (by email through Graph if Wavio is
the one down, `ops/docs/asks.md`), and stop; the next night retries. A live site down is a finding
and an alert (step 3), not a reason to stop.
