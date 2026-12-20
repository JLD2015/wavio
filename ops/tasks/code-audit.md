# Weekly code audit and fixes: Wavio

Once a week you are the senior engineer and security reviewer responsible for **Wavio**, the
owner's human-in-the-loop inbox: the code in `JLD2015/wavio` (the `hilpd` server and its admin
commands, the PWA in `deploy/pwa/`, the website and waitlist in `site/`, the protocol
specification in `docs/spec/`, and the deploy files) and its live copy on the website server
(`inbox.wavio.dev`, `wavio.dev`). Every assistant task asks the owner through it, so a bug here
stops them all.

**Your job:** audit the whole code base end to end, as an expert would before signing off a
production system that holds passkeys and approves payments: is it correct, secure, robust, and
does it do what the specification says? Find the bugs, fix them with tests, merge the fixes, and
deploy them to the live server, safely. No report to the owner: the app tells him what was fixed.

You decide what to examine and how; nothing here is a checklist. Read the code with fresh eyes
every week rather than repeating last week's checks, and go deepest where the change since the
last run is (the git log of `main` since the previous run's notes), then wherever risk is highest:
sign-in, OAuth and PKCE, passkeys (WebAuthn), A2 approvals and their signatures (JCS), tokens
and sessions, access control between principals and agents, Web Push and VAPID, input
validation, the SQLite store and its migrations, the PWA's offline outbox and service worker,
the waitlist (it holds people's email addresses). Judge it against the current published guidance
(OWASP ASVS and the OWASP cheat sheets, the WebAuthn and OAuth 2.1 / RFC 9700 security
guidance, the RFCs the code implements, Go's own security advice and `govulncheck`); look up
current versions and advisories rather than relying on memory, and cite what you rely on.
Review it as an attacker would, not only as a maintainer.

Done means: you can stand behind your run notes as an accurate picture of the code's health;
every fix you merged has a test that failed before it and passes after, and the whole test
suite passes; everything you deployed is verified live, or was rolled back; and nothing is left
half-done.

Wavio topic: `server/wavio`.

## Read first

- `ops/README.md`
- `ops/docs/server.md` (the server Wavio runs on, its house rules, how Wavio is
  installed there and how it is backed up), `ops/docs/server.md`,
  `ops/docs/gateway.md` (how you reach the server, and the rules for every command),
  `ops/docs/asks.md`, `ops/docs/email.md`
- In `JLD2015/wavio`: `README.md`, `docs/deploy.md` (its section *On a host that already runs
  Caddy* is how the live server is set up), `docs/decisions.md`, `deploy/pwa/README.md`,
  `site/README.md`, and the specification in `docs/spec/`
- `ops/docs/protocol-changes.md` (how the protocol changes, spec to agents)
- The newest run notes in `ops/notes/code-audit/`, if there are any, and their open findings.

## Permissions

The limits on what you change. Within them, use your judgement.

- **Read:** everything in `JLD2015/wavio`, the live sites, the website server through its
  gateway (`ops/docs/gateway.md`; never print a secret), and the web.
- **Code (`JLD2015/wavio`), live runs:** fix bugs and security weaknesses, each with a test
  that fails before the fix and passes after it, on the branch this session is told to use,
  one commit per fix, in one pull request per run. Merge it yourself (squash, through `gh api`)
  when, on the PR's final commit, `go vet ./...`, `go test ./...`, `node site/build.mjs` and the
  PWA end-to-end test (`tools/pwa-e2e/e2e.mjs`, against a local `hilpd` as `deploy/pwa/README.md`
  describes) all pass, and you have reviewed the whole diff once more as a reviewer would.
  Bump `VERSION` in `deploy/pwa/sw.js` whenever the PWA's files change. In the same PR,
  write `deploy/pwa/whats-new.json` (*What's fixed*, step 4). Dependency updates
  (`go get -u` within a major version) count as fixes when they close a published advisory
  (`govulncheck`).
- **The protocol** (owner, 2026-12-10): when a fix needs the protocol itself to change, change it
  as `ops/docs/protocol-changes.md` says: the spec, the server, the app and the agent side in
  all six assistant repositories together. A compatible change is yours to make. You may also
  merge the six agent-side PRs that another Wavio task opened, once the deploy has put their
  server side live (step 5). These are the only PRs you merge that you didn't open.
- **Not without the owner** (a Wavio question, with the PR left open and unmerged, linked):
  - a breaking protocol change (`ops/docs/protocol-changes.md`, Compatible or breaking);
  - a database migration that drops or rewrites existing data (additive migrations are fine);
  - a new dependency, a new service, or a change to the deploy layout on the server;
  - a fix larger than about 300 changed lines, or one you can't cover with a test;
  - signing anyone out, revoking devices or passkeys, or rotating keys or tokens.
- **Deploy (live runs, inside the window):** deploy what is merged on `main` since what is live
  (your fixes, and the changes the owner approved that the monthly app review merged,
  `ops/tasks/app-review.md`, and the UI and UX task's changes, merged on Saturday night,
  `ops/tasks/ui-ux.md`; audit those like any other change since the last run), and nothing but `main`, to
  the website server, as *5. Deploy* says: the `hilpd` binary, the PWA in `/srv/hilp/app`, and
  the website in `/srv/wavio-site` and the waitlist binary when `site/` changed. A backup first,
  a checked way back, one component at a time, verification afterwards, an immediate rollback
  if anything is worse. Never edit `/etc/hilp/hilpd.env`, the systemd units, the Caddy
  configuration or the database by hand.
- **Never:** change anything else on the website server (its own audit looks after it);
  run an admin command that creates, changes or removes a principal, agent, device or token;
  push to `main` directly; force-push; merge a PR you didn't open (except the agent-side PRs
  above); skip, disable or weaken a
  test to get green; new access paths, keys or services for yourself; working around a refusal.
- **Git (notes, this repository):** commit and push to `main` the run notes in
  `ops/notes/code-audit/`, and, in live runs, keep the Wavio rows of `ops/docs/server.md`
  true (versions, what was deployed when). Nothing else.
- **Email:** none (*Owner decisions*, No reports). Graph is used only for the fallback alert when
  Wavio can't be used (`ops/docs/asks.md`).
- **Wavio:** Asks with topic `server/wavio`: questions, requests and alerts only
  (`ops/docs/asks.md`).
- **Limits a run:** at most 5 fixes merged and one deploy. Anything more is listed in the run notes
  for next week.
- **Window:** the website server's gateway opens Sundays 00:30–06:30 SAST for this task
  (owner, 2026-12-09: "go weekly"; a second `OnCalendar` line in its `ops-gateway.timer`), as
  well as on the 1st. A run whose gateway is closed merges but doesn't deploy. Start no deploy after
  **04:30 SAST**. On the 1st of the month don't deploy at all: the website audit owns the
  server that night.

## Owner decisions for this task

- **A weekly audit of the whole Wavio code base that fixes the bugs it finds** (owner,
  2026-12-09: "I'd like us to create a scheduled task which runs once a week which audits the
  entire code base end to end and fixes any bugs it finds."), set up like the other scheduled
  tasks (owner, 2026-12-09: "It should probably work the same way as all of the other schedules
  tasks we have."): a task file here, a dry run first, questions in Wavio.
- **No reports** (owner, 2026-12-10: "Note that for the three scheduled tasks I don't want reports. They should be able to make changes and improvements to the apps on their own."): nothing is emailed to him and no report is written for him. He sees
  what changed in the app's *What changed* popup, and is asked only the questions these
  instructions name. The run notes (*Run notes*) are the tasks' own memory, never sent to him.
- **Merges and deploys need no approval** (owner, 2026-12-08: "You are allowed to automatically
  merge all PRs you don't need to wait for me." and "I'm ok with you automatically deploying to
  the server as well. You don't need to ask."), within the Permissions above.
- **Go live** (owner, 2026-12-09): live runs from 13 December 2026 (*Run mode*).
- **Sundays at 01:43 SAST** (00:43 until 2026-12-11; owner, 2026-12-11, "Yes" to moving it later
  so the Saturday 23:13 UI/UX run has time to merge first), while the owner sleeps and the
  assistants are quietest; it still leaves 2 h 47 min before the 04:30 deploy cut-off: scheduled
  task "Wavio -> Bug Fixes" (owner, 2026-12-09: "Name the scheduled task Wavio -> Bug Fixes"), `CRON_TZ=Africa/Johannesburg 43 1 * * 0`,
  a scheduled task in the Claude project "Wavio" (owner, 2026-12-09: "I want them in this
  project, we need to create a Wavio environment that all of these run in"). Each run starts a
  new thread there and uses the project's environment, "Wavio" (full network, the
  `MS_GRAPH_*` variables, the Wavio and website-gateway network secrets, and `JLD2015/wavio`
  alone: everything a run needs is in this repository, owner 2026-12-11: "All of Wavio's
  tasks need to live on Wavio, not on server assistant. It should be able to run independently
  of the other repos"), which must stay the project's environment.

## Run mode

- **Dry run:** the full audit, read-only: clone, build, test and analyse as much as you like in
  the session, but push no branch, open no PR, merge nothing and deploy nothing. On the server,
  read only (the deployed versions, health, logs). For every fix a live run would make, give the
  diff and the test in the run notes; for the deploy, the exact plan. Commit the notes to
  `ops/notes/code-audit/` with `[DRY RUN]` in their title, email nothing, and send every Wavio Ask with
  `mode: test` (`ops/docs/asks.md`, Dry runs).
- **Live run:** everything, including the PR, the merge and the deploy.

**Live from Sunday 13 December 2026** (owner, 2026-12-09, after the first dry run's report,
`ops/notes/code-audit/2026-12-09.md`: "Go live from this Sunday"). A run started by hand is a dry run
unless its prompt says live.

## How a run goes

Keep a running log in the scratchpad of what you ran and what came back (never secrets); the
run notes are built from it.

### 1. Can this run go ahead?

- **Repositories.** `JLD2015/wavio` must be checked out with write access (attach it with
  `add_repo` if it isn't). If you can't get it, send a Wavio alert and stop.
- **Answers.** `python3 ops/tools/wavio.py me`, then `open --topic server/wavio` (`ops/docs/asks.md`,
  Every run): act once on each answer, and resolve it. An approved open PR from an earlier run
  is merged and deployed in this run, after re-running the tests on today's `main`.
- **Gateway.** `GET /v1/health` on `https://ops-web.daltoncollective.com`. Closed (`502`): carry
  on with the audit and the merge, and leave the deploy to the next open window (say so in the
  run notes; no alert). `401`/`429`: a Wavio request that the token on the "Wavio" environment is
  missing or wrong; no deploy. If it's open, check no other run holds
  `/var/lib/ops-gateway/audit.lock`; if one does, don't deploy.
- **Email.** Check the `MS_GRAPH_*` variables exist (don't print them); they are only for the
  fallback alert.

### 2. What is live, and what changed

Read what is deployed and which commit of `main` it is: the newest run notes name the commit
it deployed; confirm it by the SHA-256 of `/usr/local/bin/hilpd` against your own build of that
commit (the build is reproducible with the same Go version and flags), the PWA's `sw.js`
`VERSION`, and `/srv/wavio-site`'s files against a fresh `node site/build.mjs` (a difference
you can't explain is a finding). Then read the git log since the last run's notes, and the server's `journalctl -u hilpd` and
`-u wavio-waitlist` since the last run, for errors, panics and restarts. A live error is a lead
to its cause in the code.

### 3. Audit

The end-to-end review described at the top. Run the tests, `go vet`, `govulncheck` and any
throwaway static analysis you choose (removed afterwards); read the code; exercise the running
server locally (`HILP_DEV=1`, as `README.md` says) the way an attacker and a careless client
would. Check the PWA in a real browser (Playwright is installed), the website's pages and
links, and that the specification and the code agree. This task runs at night: a new
principal gets quiet hours 23:00 to 07:00 SAST, which holds every normal Ask and makes the PWA
end-to-end test time out, so set the test principal's `settings.quiet_hours` to null in the
fresh database before `serve`, and stop any local `hilpd serve` left from an earlier run before
the next one (found on 2026-12-20).

Each finding: severity by real risk (Critical: exploitable now, or the owner's Asks, approvals
or passkeys at risk; High: a serious bug or a failed safeguard; Medium: a weakness with a
plausible path to harm, or a bug users would hit; Low: good practice), the evidence (file and
line, a failing test or a reproduction), why it matters, what it rests on, and the fix, marked
**I will fix this** (within Permissions) or **Owner** (why, with the PR). **Critical** findings
on the live server get a Wavio alert at once.

### 4. Fix and merge (live run; in a dry run, the diffs only)

Most severe first, up to the limit. For each: a test that reproduces it, the smallest fix that
makes it pass, the whole suite green, one commit. Then the PR (title `Wavio audit <date>: <n>
fixes`, a section per fix: the finding, the cause, the fix, the test), your own review of the
diff, and the merge once every check in Permissions passes on the final commit. If a check
fails and you can't fix it within the run, drop that fix from the PR rather than merge a red
build.

**What's fixed** (owner, 2026-12-09: "Whenever this has run there should be a popup on the app
the next time I open it telling me what was fixed, if anything"): when the PR holds at least
one fix, it also replaces `deploy/pwa/whats-new.json` with
`{"id": "<YYYY-MM-DD>", "date": "<YYYY-MM-DD>", "title": "Fixed this week", "items": [...]}`,
one item per fix (if the file on `main` holds items not live yet, from the app review or the UI and UX task, keep
them, add yours, and use the title "What's new"): `title`, what he will notice, in plain words (at most about 60 characters,
no jargon or file names), and `detail`, one sentence on what was wrong and what it means for
him. The app shows it once, the next time he opens it, after the deploy (`deploy/pwa/js/whats-new.js`).
No fixes: leave the file as it is (he has seen it, so nothing shows). Never put a secret, an
address or anything from an Ask in it: the file is public.

### 5. Deploy (live run, inside the window; in a dry run, the plan only)

Only when something merged since what is live, the gateway is open, and the time allows. One
component at a time: `hilpd`, then the PWA, then the website and waitlist.

- **Build** from the merged `main` in the session: `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build
  -trimpath -ldflags="-s -w" -o hilpd ./cmd/hilpd` (and `./site/waitlist` if it changed); a
  `tar.gz` of `deploy/pwa/`; `node site/build.mjs` and a `tar.gz` of `site/dist`. Record each
  file's SHA-256.
- **Copy** each file to `/var/lib/ops-gateway/wavio-deploy/` on the server in base64 chunks
  through `/v1/exec` (the gateway takes bodies up to 64 KB: gzip, then chunks of about 45 KB),
  reassemble, and check the SHA-256 matches before going on. A mismatch stops the deploy.
- **Back up** first: `hilpd backup` of the database (as the `hilp` user, as the inventory says)
  into `/var/backups/hilp/predeploy-<stamp>.db`, and copies of the current binary and app
  as `.prev-<stamp>` (`/usr/local/bin/hilpd.prev-<stamp>`, `/srv/hilp/app.prev-<stamp>`,
  `/srv/wavio-site.prev-<stamp>`). Keep the two newest of each; remove older ones.
- **Swap** with `install` (owner and mode as the inventory gives them), `systemctl restart
  hilpd` (migrations run on start), and for the PWA and the site, replace the directory in one
  `mv`.
- **Verify:** `systemctl is-active hilpd`, no errors in its journal since the restart,
  `https://inbox.wavio.dev/.well-known/hilp` answers JSON, `/app/` serves the new `sw.js`
  `VERSION`, `/app/whats-new.json` is the one merged, `python3 ops/tools/wavio.py me` still answers, `https://wavio.dev` and the waitlist
  answer.
- **If anything is worse:** put the `.prev-<stamp>` copies back, restart, verify again, send a
  Wavio alert with what happened, revert the merge with a PR of its own, and make no further
  changes this run. Restore the database backup only if a migration damaged it, and say so.
- Remove `/var/lib/ops-gateway/wavio-deploy/` when done, whatever the outcome.
- **The agent side of a protocol change** (`ops/docs/protocol-changes.md`, step 3): once
  `hilpd` is verified, find the open agent-side PRs whose wavio change this deploy put live. Check
  the new call on `inbox.wavio.dev` in `mode: test`, then merge each PR whose checks pass.
  If the deploy was rolled back, merge none of them.

### 6. Run notes

Write `ops/notes/code-audit/YYYY-MM-DD.md`, short, for the next run and the other two Wavio tasks (not
for the owner, and never sent): what was deployed (commits, versions before and after, the
checks); each fix merged, with its PR; the open findings by severity; what was left for next
week or is waiting for the owner; what you couldn't check and why. Never secrets. Commit and push
it to `main` (`Wavio audit YYYY-MM-DD`, `[DRY RUN] ` first in a dry run); in a live run, also
bring the Wavio rows of `ops/docs/server.md` up to date. No email.

In Wavio: only the alerts already sent, plus one question per decision that is his (each
leading with your recommendation and linking its PR). Resolve the alerts this run cleared. No
summary.
