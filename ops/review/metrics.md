# Metrics

How the task review (`ops/tasks/task-review.md`) measures every Wavio task. One row per run in
`ops/review/metrics.csv`; a column a task doesn't have is left empty. A definition here changes
only by its own experiment (*Fixed core* rule 4 of the task review), with the old and new
computed side by side for at least four weeks; past rows are never rewritten.

## The roster

The tasks the review measures (step 2 keeps this list true; a new task is added the night its
file appears).

| Task (`task` column) | File | Scheduled task | Topic | Notes |
|---|---|---|---|---|
| `code-audit` | `ops/tasks/code-audit.md` | "Wavio -> Bug Fixes", Sundays 01:43 | `server/wavio` | `ops/notes/code-audit/` |
| `app-review` | `ops/tasks/app-review.md` | "Wavio -> App Improvement", Sundays 05:37 | `server/wavio-app` | `ops/notes/app-review/` |
| `ui-ux` | `ops/tasks/ui-ux.md` | "Wavio -> UI/UX", Saturdays 23:13 | `server/wavio-ui` | `ops/notes/ui-ux/` |
| `task-review` | `ops/tasks/task-review.md` | "Wavio -> Task Review", Sunday to Friday 23:47 | `server/wavio-review` | `ops/notes/task-review/` |

## Columns of `metrics.csv`

| Column | What it holds |
|---|---|
| `date` | the run's date (Africa/Johannesburg), `YYYY-MM-DD` |
| `task` | the roster name |
| `run` | the run's notes file (`ops/notes/<task>/<file>`), or `none` when it left none |
| `mode` | `live` or `dry` (dry runs are recorded but never used in a baseline) |
| `kind` | `run`, or `late` for values of an earlier run known later (same `date`, `task`, `run`) |
| `finished` | 1 if the run did everything its file asks and left its notes; 0 if it stopped early, timed out or left none |
| `minutes` | how long it ran, from fired to its last commit or Ask, if known |
| `checks_first_try` | 1 if its PR's checks all passed the first time they ran, 0 if not, empty with no PR |
| `merged` | changes merged (a PR section or commit the task file counts as one change) |
| `lines` | lines changed in its merged PR(s), excluding notes, screenshots and `whats-new.json` |
| `undone_later` | of this run's merged changes, how many a later run reverted, re-did or had to fix within 14 days (`late` rows) |
| `deployed` | code audit: 1 deployed and verified, 0 not (closed window, failed, rolled back), empty for other tasks |
| `asks` | Asks it sent to the owner (questions, requests, alerts) |
| `answered_option` | of those, answered with one of the options as offered |
| `own_words` | answered with his own text instead of an option ("Something else", typed answer) or with a note that changed the answer |
| `declined` | answered `no`, declined or dismissed |
| `expired` | expired or put off without an answer |
| `withdrawn` | withdrawn by the task |
| `carried_over` | items its notes leave for next time that its previous notes had already left |
| `whats_new` | items it added to `whats-new.json` |
| `quiet` | task review only: 1 on a night with nothing to measure |
| `experiments_started` | task review only |
| `kept` / `reverted` | task review only: verdicts given tonight |
| `reverted_early` | task review only: experiments reverted because they broke a run (a failed run traced to the change) |
| `note` | why a value is empty, or anything that explains an odd value |
| `idle` | any task: 1 if the run fired and found nothing to do (no change, no Ask, nothing measured beyond its own quiet row), 0 otherwise (added 2026-12-16) |
| `stood_down` | any task: 1 if the run stopped because another run of the same task already had the slot (a duplicate), 0 otherwise (added 2026-12-16) |
| `cost_usd` | any task: what the run cost, `usage.cost_usd` from its session record (`get_session` on the session `list_triggers`' `last_run.session_id` names, `cse_` read as `session_`), rounded to cents; empty when the session can't be found, and on the review's own row (its cost isn't final when written) (added 2026-12-20, E7) |

`idle` and `stood_down` were added on 2026-12-16 at the end of each row; rows before that date
have no value for them (read as empty, never back-filled). `cost_usd` was added on 2026-12-20 the same way.

## Derived metrics (computed from the rows, used in experiments)

| Metric | Formula, over a set of live runs |
|---|---|
| `finish_rate` | mean of `finished` |
| `checks_first_try` | mean of `checks_first_try` |
| `stick_rate` | 1 − (sum `undone_later` / sum `merged`) |
| `fit_share` | sum `answered_option` / (sum `answered_option` + `own_words` + `declined` + `expired`) |
| `own_words_share` | sum `own_words` / the same denominator |
| `declined_share` | sum `declined` / the same denominator |
| `asks_per_run` | mean of `asks` (fewer is better only while `fit_share` holds) |
| `carry_over` | mean of `carried_over` |
| `deploy_rate` | code audit: mean of `deployed` |
| `minutes` | median of `minutes` |
| `cost` | median of `cost_usd` (lower is better while the task's output holds) |
| `words` | `wc -w` of the instruction file an experiment changes, before and after (lower is better while the task's output holds; added 2026-12-22) |
| `idle_share` | mean of `idle` over a task's runs (lower is better; a task mostly idle runs too often) |
| `runs_per_week` | a task's rows of `kind` `run` (stood-down duplicates excluded) per 7 days, with its schedule in force |
| `duplicate_runs` | sum of `stood_down` (lower is better; each is a run the slot didn't need) |
| `review_keep_rate` | task review: sum `kept` / (sum `kept` + `reverted`), over the last 8 weeks |
| `review_broke` | task review: sum `reverted_early` over the last 8 weeks (lower is better) |

## Adding a task

When a new file appears in `ops/tasks/`, add it to the roster above, use every standard column
that applies to it, and, if what makes it good isn't captured by them, add its own column here
(defined before its first run is measured, so no definition is chosen to flatter a result). Its
first two live runs are its baseline.
