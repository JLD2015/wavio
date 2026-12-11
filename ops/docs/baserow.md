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
| Kind | `task` 4007, `self` 4008, `defect fix` 4009 |
| Status | `running` 4010, `extended` 4011, `kept` 4012, `reverted` 4013, `abandoned` 4014, `declined` 4015 |
| Direction | `up` 4016, `down` 4017 |

## Experiments

One row per change the task review makes to the tasks' instructions (its own included), written
**before** the change merges, and completed when step 6 judges it. A proposal the owner said
`no` to is a row with Status `declined`. Referred to by its id (`E<YYYYMMDD>-<n>`) in PRs, commits
and notes. At most one row `running` or `extended` per task and metric (*Fixed core* rule 3).

| Field | Type | What goes in it |
|---|---|---|
| Experiment | text (primary) | `E<YYYYMMDD>-<n>`: the night it was written, then 1, 2, … |
| Task | text | the roster name (`code-audit`, `app-review`, `ui-ux`, `task-review`, or a new one) |
| Kind | single select | `task` (another task's file), `self` (the review's own file), `defect fix` |
| Status | single select | `running`, `extended`, `kept`, `reverted`, `abandoned`, `declined` |
| Change | text | the change in one line, with the file and step, e.g. `ops/tasks/ui-ux.md step 5: ask for X before Y` |
| Finding | long text | what was seen, with its evidence (a notes line, a PR, an Ask id) |
| Hypothesis | long text | `If <change>, then <metric> will <move> by at least <minimum effect>, because <why>.` |
| Metric | text | the one primary metric, by its name in `ops/review/metrics.md` |
| Direction | single select | `up` or `down`: which way is better |
| Minimum effect | text | the smallest change worth keeping, set before any data |
| Guards | long text | one per line: guard metric, its baseline value, its tolerance |
| Baseline | text | the primary metric's mean before the change |
| Baseline n | number | how many runs it covers (at least 2) |
| Baseline window | text | `<YYYY-MM-DD> to <YYYY-MM-DD>` |
| Window | text | runs to judge on, e.g. `2 runs of ui-ux` (moved once at most when extended) |
| Started | date | the day the change merged (empty until it has) |
| Check after | date | the earliest night the window can close |
| Before text | long text | the exact lines changed, as they were, for a revert |
| PR | text | the pull request's link |
| Result | long text | the measured values: metric `baseline -> window` (n runs), and each guard |
| Decision | long text | one sentence: what was decided and why, and what was learned |
| Decided | date | when it was kept, reverted, abandoned or declined |
| Revert PR | text | the pull request that reverted it, if any |
| Notes | long text | dated lines: an extension and why, the owner's word, anything else |
