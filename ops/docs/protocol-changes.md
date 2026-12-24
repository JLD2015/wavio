# Changing the Wavio protocol

The three Wavio tasks (`ops/tasks/code-audit.md`, `ops/tasks/app-review.md`,
`ops/tasks/ui-ux.md`) may change the HILP protocol itself when a change needs it (owner,
2026-12-10: "Note that sometimes the protocol itself may also need to be updated, for example
the recall ability we've just added. Make sure the tasks are able to do this."). The example he
means is Ask withdrawal (wavio PR 8, with the agent side in the six assistant repositories'
`docs/wavio.md` and `tools/wavio.py`, server-assistant PR 43). A protocol change is never half
done: the spec, the server, the app and every agent move together, in the order below, and no
agent ever breaks.

## What counts as the protocol

Anything in `docs/spec/` of `JLD2015/wavio`: the wire format, the Agent API, the Client API,
the push gateway, discovery (`/.well-known/hilp`), error codes, and what an Ask, an answer or an
event may carry. The **agent side** is the shared convention in the six assistant repositories
(`JLD2015/server-assistant`, `accounting-assistant`, `property-assistant`, `home-assistant`,
`quantitative-assistant`, `personal-assistant`): `docs/wavio.md` (its shared core) and
`tools/wavio.py`, which are the same in all six apart from each repository's header (agent,
topics, examples).

The Wavio tasks have a seventh copy of the agent side in this repository, `ops/tools/wavio.py`
and `ops/docs/asks.md` (agent `mira.server`, topics `server/wavio*`): change it in the same
PR as the wavio change, the same way.

There are two versions. **HILP 2.0** (`docs/spec/2.0/`, header `2.0-draft` until the owner picks its
date) is what the server, the app and `ops/tools/wavio.py` run since 2026-12-24. **2027-01**
(`docs/spec/`) is still spoken for agents that haven't moved, and gets fixes only: new things go in
2.0. Retiring 2027-01 needs no agent left on it, and the owner's yes.

## Compatible or breaking

- **Compatible** (the task decides it, within its own Permissions and limits): an addition that
  an existing agent and the installed app can ignore. That means a new optional field, a new
  endpoint, a new optional parameter, or a new error code on a new endpoint only. The spec
  already says unknown fields are ignored (`docs/spec/README.md`, Conventions). It keeps its version. It must not change what an existing field, endpoint or code means.
- **Breaking** (a **big** change: one Wavio question to the owner, leading with your
  recommendation, nothing built until he answers `yes`, built exactly as approved): anything
  else. That covers a removed or renamed field or endpoint, a changed meaning or default, a new
  required field, a new value in an enum that clients don't ignore, or a change to sign-in,
  approvals and their signatures, or who can see or answer what. A breaking change gets a
  **new version** (`HILP-Version: YYYY-MM`). The server speaks the old and the new version side
  by side, and discovery lists both. The old version is retired only once all six agents and
  the app have moved, and only after another `yes` from him. The question says what each
  repository's `tools/wavio.py` and `docs/wavio.md` will change.
- When in doubt, it is breaking.

## How a change goes in

1. **Wavio first, in one PR** (the task's own PR in `JLD2015/wavio`): the spec in
   `docs/spec/`, the server, the PWA if it shows or sends it, tests for the new behaviour *and*
   a test that an old-style request still works, and a line in `docs/decisions.md` (the change,
   why, the date, compatible or which version). Merged by the task as its Permissions say. The
   Sunday code audit deploys it.
2. **The agent side, one PR per assistant repository, all six.** In the same run, on the branch
   that session is told to use, open one PR in each of the six repositories, changing only
   `tools/wavio.py` and the shared core of `docs/wavio.md`, word for word the same in all six.
   `tools/wavio.py` must keep working against the server that is live now: it uses the new
   feature only when the server offers it (discovery, or a clean fallback on `404`/`400` with
   one line telling the run what is missing), and it stays standard library plus `curl`
   (`cryptography` only for `check`). Test it against a local `hilpd` built from the merged
   `main`, both the new call and the old ones it touches (`ask`, `get`, `use`, `resolve`, `withdraw`,
   `check`), and run `python3 tools/check-vectors.py` in this repository. Each PR links the wavio PR.
3. **Merge the agent side once the server is live.** If the change is compatible and the
   fallback works against the live server, the task that opened the six PRs merges them when
   their tests pass. Otherwise they stay open, and the code audit merges them after the deploy
   that puts the server side live (`ops/tasks/code-audit.md`, step 5). The audit is allowed
   to merge these six PRs, though it did not open them, and only these. It checks the feature
   first on `inbox.wavio.dev` (`python3 ops/tools/wavio.py me`, then the new call in `mode: test`).
4. **Tell the runs what is new.** If the assistant tasks should *use* the new ability (as every
   run now withdraws stale questions), the rule goes in the shared core of `docs/wavio.md`,
   where every task already reads it. Don't edit the assistants' `CLAUDE.md` or task files: if a
   task file has to change, say so in your run notes and in a Wavio question to the owner.
5. **Record it** in your run notes (no report goes to the owner): the change, compatible or breaking, the wavio PR, the six assistant PRs and
   whether each merged, and what the assistants now do differently. Add a line to
   `deploy/pwa/whats-new.json` if he will notice it in the app.

## Limits

- At most **one protocol change a run**, and none in a run that also deploys a breaking one.
- Never change who may answer, the rules for signing approvals or authentication as a "compatible"
  change. Never weaken a check to make an old agent pass. Never touch anything in the
  assistant repositories except `tools/wavio.py` and the shared core of `docs/wavio.md`. Never
  push to their `main` directly.
- In a dry run: the design, the spec diff and the six agent-side diffs go in the run notes. Push
  nothing, open nothing, merge nothing.
