# Efficacy eval runbook

Tracked procedure. The missing `.archivist/plans/efficacy-crud-fixture.md` does not apply. Agent launches stay manual IDE Tasks. This file is the gate list.

Arms are serial. One checkout: `$EFFICACY_WORK/project` (default `~/.cache/archivist-efficacy/project`).

## Before any arm

1. `make efficacy-preflight RUN=evals/runs/<UTC>`
2. `move_agent_to_root` into the fixture. Do not launch a Task from the Archivist repo.
3. If the fixture workspace has a live `user-archivist` (`tools/search.json`), disable it there. Other workspaces and `STATUS.md` error stubs do not count.
4. `scripts/efficacy-gate.sh launch <arm> [snapshot]` must exit 0. Do not launch when it fails. Cwd must be the fixture.

Wall stamps: `make efficacy-wall RUN=... NAME=<arm> EDGE=start|end` with an unsandboxed shell. Score fails without both files.

## Seed

1. `./scripts/efficacy-fixture.sh --prepare with`
2. `scripts/efficacy-gate.sh launch seed`
3. Wall start, Task with `prompts/seed.md`, wall end.
4. `./scripts/efficacy-score.sh <run> seed seed.db --agent <id>`
5. `./scripts/efficacy-snapshot.sh <run>` writes `<run>/snapshot/archive.db`

## With / plan / control

1. `--prepare feature <run>/snapshot` or `--prepare plan <run>/snapshot` or `--prepare control`
2. `scripts/efficacy-gate.sh launch with|plan|control <run>/snapshot` (snapshot only for feature/plan)
3. Wall, Task (`prompts/feature.md` or `feature-plan.md`), wall end. Plan: `accept`, then `continue` until no pending phase (at most 4).
4. `./scripts/efficacy-score.sh <run> <arm> <arm>.db --agent <id>...`

Seed, with, and plan fail unless `commands.log` has `source` `mcp`. `cli` is not a pass.

## Do not

- Task from this repo (inherits `user-archivist`)
- Sandboxed `./bin/archivist` for writes (fixture HOME is outside the workspace)
- Score after the next `--prepare` (one checkout)
- Skip `efficacy-gate.sh launch`
