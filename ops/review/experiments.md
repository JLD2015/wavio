# Experiments

Every change the task review (`ops/tasks/task-review.md`) makes to the Wavio tasks'
instructions, its own included: an **experiment** (a hypothesis judged on measurements) or a
**defect fix**. Written here *before* the change is merged; the verdict is added when its window
closes (step 6). Only the task review edits this file, and never an earlier verdict.

## Open

One block per experiment:

```
### E<YYYYMMDD>-<n> · <task> · <one-line change>
- Finding: <what, with evidence: notes line, PR, Ask>
- Hypothesis: if <change>, then <metric> will <move> because <why>
- Primary metric: <name from metrics.md>; baseline <value> (mean of n=<k> runs, <dates>); predicted <up|down>; minimum effect <value>
- Guard metrics: finished (no drop), checks_first_try (no drop), declined_share (tolerance +<x>), <others>
- Window: <n> runs of <task> (extend once at most)
- Started: <date>, PR <link>
- Verdict: (blank until judged)
```

_None yet._

## Closed

Same blocks, moved here with their verdict: `kept: <metric> <baseline> -> <window value> (n=<k>)`
or `reverted <date>: <metric> <baseline> -> <window value> (n=<k>); learned: <one line>`, or
`abandoned: <why>`.

_None yet._

## Declined

Proposals the owner said no to (step 1), never raised again without new evidence.

- _None yet._
