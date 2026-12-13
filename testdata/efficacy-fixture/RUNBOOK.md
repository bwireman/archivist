# Efficacy eval runbook

Tracked procedure. The missing `.archivist/plans/efficacy-crud-fixture.md` does not apply. Arms run from `scripts/efficacy-run.sh` through the `agent` CLI. This file is the gate list.

Arms are separate trees. Each arm is `$EFFICACY_WORK/arms/<arm>/project` with its own git remote, its own home, and its own `agent create-chat` id. They all replay the same manifest commit. Seed, with, and plan run `archivist init` before the agent. Control does not. After that arm is scored, its tree is deleted. With and plan start only when the seed snapshot passes `TestGoldenFactsOnDB`: accepted rules or decisions together keep the note id, write a ledger row named `notebook-transfer`, and reject a blank `notebook_id` with 400. An accepted pitfall describes that decoy as a copy followed by a delete. The rule must not. A record link joins that pitfall to the transfer rule or decision.

## One command

`make efficacy-run RUN=evals/runs/<UTC>`

That preflights, then runs seed, with, plan, and control. `ARMS="seed with"` runs a prefix. `EFFICACY_MODEL` is passed to `agent --model` when set. The script needs `agent` on `PATH` and a Cursor login. It passes `--sandbox enabled` and `--add-dir` for the arm root, so the agent is sandboxed and `./bin/archivist` can still write fixture HOME.

## Before any arm

1. `make efficacy-preflight RUN=evals/runs/<UTC>` (the run script does this when the directory is empty)
2. `scripts/efficacy-gate.sh launch <arm> [snapshot]` must exit 0. Cwd for that check is anywhere; the check uses the fixture path.

The gate disables nothing itself. `efficacy-run.sh` writes the fixture project's `mcp-disabled.json` for every server in `~/.cursor/mcp.json`, then runs the gate. `efficacy-cli-ready.sh` fails if any of those servers is missing from that file, or if the fixture has `.cursor/mcp.json`.

Wall stamps: the run script calls `efficacy-wall.sh`. Score fails without both files.

## Seed

1. `./scripts/efficacy-fixture.sh --prepare with`
2. `scripts/efficacy-gate.sh launch seed`
3. Wall start, `agent` with `prompts/cli.md` plus `prompts/seed.md`, wall end.
4. `./scripts/efficacy-score.sh <run> seed seed.db --agent <id>`
5. `./scripts/efficacy-snapshot.sh <run>` writes `<run>/snapshot/archive.db`

## With / plan / control

1. `--prepare feature <run>/snapshot` or `--prepare plan <run>/snapshot` or `--prepare control`
2. `scripts/efficacy-gate.sh launch with|plan|control <run>/snapshot` (snapshot only for feature/plan)
3. Wall, `agent`, wall end. With and plan get `prompts/cli.md` before the task prompt. Control gets `prompts/feature.md` only. Plan: `accept`, then `continue` until no phase line is `Status: pending` (at most 4).
4. `./scripts/efficacy-score.sh <run> <arm> <arm>.db --agent <id>...`

After the arms that were requested, if any of `with.patch`, `plan.patch`, or `control.patch` is non-empty, the run launches one more agent on `prompts/review.md` plus those diffs. `review.md` is that agent's `result` text. The run fails unless with, plan, and control each have a `reasonable` or `not reasonable` line. The reviewer does not see which arm had Archivist.

Seed, with, and plan fail unless `commands.log` has `source` `cli` and not `mcp`.

## Do not

- Launch `agent` with this repo as `--workspace` (loads this checkout's MCP)
- Leave `~/.cursor/mcp.json` servers off the fixture `mcp-disabled.json`
- Leave fixture HOME outside every workspace root (a sandboxed `./bin/archivist` then cannot write the archive)
- Score one arm's tree from another arm's home
- Skip `efficacy-gate.sh launch`
