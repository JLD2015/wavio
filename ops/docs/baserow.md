# Baserow: database Wavio

The task review's **experiments** live in Baserow (owner, 2026-12-11: "Some of them actually set
up an experiments table on Baserow for this. This makes a lot of sense."), in Wavio's **own**
database and token, so the Wavio tasks need no other repository or database. Only the task
review (`ops/tasks/task-review.md`) writes it; anyone may read it. The per-run measurements stay
in `ops/review/metrics.csv`.

## Access

- `https://database.daltoncollective.com`, database **Wavio** (id `265`), workspace "Dalton
  Collective" (`74`); table **Experiments** (id `898`). Created 2026-12-11 by an authoring
  session through the owner's browser.
- Token **`wavio-tasks`** (database token id `8`): create, read and update on database Wavio
  only, **no delete**. It is a network secret on the "Wavio" cloud environment for
  `database.daltoncollective.com` (header `Authorization`, value `Token <key>`), so the proxy
  adds it to every request to that host. Send no `Authorization` header yourself, and never
  print or look for the token. `GET /api/database/tokens/check/` answers `{"token":"OK"}` when
  it works.
- Rows, with field names: `GET /api/database/rows/table/898/?user_field_names=true&size=200`
  (follow `next`). Create: `POST` the same URL with a JSON object of fields. Update:
  `PATCH /api/database/rows/table/898/<row id>/?user_field_names=true` with only the fields that
  change. **Never delete a row.**
- **A single select is filtered by its option's id, never by its text:**
  `&filter__Status__single_select_equal=4010`. Given the text instead, Baserow ignores the
  filter and returns every row (found by the other automations, 2026-11-20). After any filtered
  read, check every row matches. Single selects are *written* as the option's text
  (`"Status": "kept"`); dates as `YYYY-MM-DD`; numbers as plain numbers.
- The token can't change tables, fields or options. If one is missing or wrong, say so in the
  night's notes and, if it stops the work, one alert on `server/wavio-review`.

**Option ids** (read 2026-12-11):

| Field | Options (id) |
|---|---|
| Status | `running` 4044, `extended` 4045, `kept` 4046, `reverted` 4047, `superseded` 4048 |

## Experiments

**The task review's experiments, one row each**, mirroring the Personal database's Experiments
table field for field (owner, 2026-12-11: "Mirror that"): every change the review makes to the
instructions (its own included), with what it expected, how it is measured, and whether it was
kept. Written only by the task review, **before** the change merges; read by anyone. Referred to
as `E<row id>` in commits, PRs and notes.

| Field | Type | What goes in it |
|---|---|---|
| Experiment | single line text (primary field) | the change in a few words, e.g. `UI/UX: ask for X before Y` |
| Task | single line text | the roster name of the task it changes (`code-audit`, `app-review`, `ui-ux`, `task-review` for the review itself, or a new one) |
| File | single line text | the file and step, e.g. `ops/tasks/ui-ux.md step 5` |
| Status | single select | `running`, `extended`, `kept`, `reverted`, `superseded` (a later change replaced it, or its task was removed) |
| Hypothesis | long text | written before the change: the finding and its evidence, then `If <change>, then <metric> will <move> because <why>.` A defect fix says `defect fix:` and what was broken |
| Metric | long text | the exact definition, by its name in `ops/review/metrics.md`, and which way is better |
| Baseline | single line text | the value before, and the window, e.g. `0.5 per run, runs 2026-11-29..12-10` |
| Baseline n | number | how many runs it covers (at least 2) |
| Target | single line text | the result that counts as better, set before the change: the direction and the minimum effect |
| Guardrails | long text | the metrics that must not get worse, with their values before and their tolerance |
| Started | date | the day the change was merged |
| Evaluate after | date | when the window ends (the run on or after it measures); moved once at most when extended |
| Result | long text | the measured values (metric and guardrails), the window and n, and one line on what was learned |
| Decided | date | when it was kept, reverted or superseded |
| Commit | single line text | the commit's sha in `main` (for a revert) |
| PR | single line text | the pull request's link |
| Notes | long text | dated lines: an extension and why, the owner's word, a revert's sha |

Rules: never delete a row; at most one row `running` or `extended` per task and metric (*Fixed
core* rule 3). A proposal the owner declined is not a row: it goes in
`ops/notes/task-review/declined.md`.
