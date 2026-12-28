---
name: sweeps
description: Use when changing autonomous maintenance sweeps (SWEEP_ENABLED) — the scheduler, task catalog and prompts, cooldowns, per-run cost guards, aborted-run salvage, base-branch resolution, or the manual /sweep trigger.
---

# Autonomous maintenance sweeps

With `SWEEP_ENABLED=true` a **third** loop runs beside the Linear and PR-watcher loops, sharing the `WaitGroup` so shutdown drains in-flight tasks. Off by default.

```
sweep loop → scheduler.DueIn (cron SWEEP_SCHEDULE or fixed SWEEP_INTERVAL) → scheduler.Plan (SWEEP_REPOS or all cloned repos × task catalog)
  → filter by cooldown (per-repo, per-task, from state store)
  → pipeline.processSweepTask (bounded, shares the worker pool + active-set)
  → repo.CreateWorktreeWithBranch → agent.Run (task-specific prompt) → commit/push → gh pr create
```

## Tasks, cooldowns, PRs

- The catalog lives in `internal/sweep/task_*.go`; each file registers a task at init. Current tasks: `lint-cleanup` (weekly), `dead-code` (biweekly), `deps-update` (weekly), `test-coverage` (biweekly), `doc-drift` (biweekly), `modernize` (biweekly), `bug-scan` (biweekly, high-confidence defects only). `SWEEP_TASKS` scopes them.
- Each task has a per-repo **cooldown** in the state DB (`sweep_states`, `state.SweepState`). A run that fails on an expired login (`describeAgentFailure(...).auth`) does **not** record it: the task never ran, so it should retry next cycle once login is restored.
- Branches are `noctra/sweep-<task>`, identifiers `SWEEP-<repo-slug>-<task>`; the [`naming`](../naming/SKILL.md) skill has why they differ. Sweep PR bodies carry `NoctraPRBodyMarker`, so auto-iterate claims them, and a `maintenance` label so humans can bulk-close them.
- Budget pause/exceeded skips sweeps, like ticket work.
- One cycle can land **two tasks on the same repo** (`scheduler.roundRobin` revisits repos on a second pass), and every worktree helper mutates the **shared clone** under its `.git/config` lock. `internal/repo` serialises them per clone via `lockRepo`; without it the loser fails with `could not lock config file .git/config` and its task is silently dropped. Keep any new clone-mutating `git` call inside that lock.

## Base branch

Precedence, resolved in `scheduler.repoTargets`/`Plan` into `Job.MainBranch` (which feeds the worktree base, the `branchAhead` compare and the `gh pr create` base together):

1. an `@branch` suffix on the `SWEEP_REPOS` entry (`scheduler.parseSweepRepoRef`);
2. the matching Linear project's `Branch:` directive (`linear.ListProjects` → `Project.RepoDirective`, matched by `github.ExtractOwnerRepo`; discovery-path repos are keyed off their `origin` via `repo.OriginRemoteOf`);
3. the repo's GitHub default branch (`origin/HEAD`);
4. `MAIN_BRANCH` for `SWEEP_REPOS` entries; repos found by scanning the clone directory fall back to `main` (`repo.DefaultBranchOf`).

## Per-run cost guards

The daily `MAX_DAILY_*` caps only gate *between* dispatches; a run in flight isn't stopped by them. Two per-run bounds close that gap:

1. `SWEEP_TIMEOUT_MINUTES` (default 40) caps wall-clock, shorter than the ticket `AGENT_TIMEOUT_MINUTES`. `sweep.PromptFor` appends the limit to every task prompt, with a rule not to diagnose failures the change did not cause.
2. `AGENT_MAX_TOKENS` (`config.AgentMaxTokens`, wired into every `agent.RunOptions.MaxTokens`) aborts *any* run once cumulative tokens cross it. The shared `agent.usageMeter` in `runCLI` sums usage once per model call and cancels on breach (`agent.ErrTokenCapExceeded`) for every backend that reports usage per call (Claude, Copilot, Antigravity); Codex reports only at the end of a turn, so the timeout bounds it. Tokens here are input, cache writes and output; cache reads are priced into cost but not counted. Sweeps get a `config.DefaultSweepMaxTokens` (2M) floor when it is unset.

**Before December 2026 the ceiling was miscounted**, so treat older numbers (the 2M, 5M and 8M ceilings, "productive runs finish under 1M") as a different unit. The stream counted each message once per content block (about 2x), and every turn's cache read of the whole context (75–95% of the count, at a tenth or less of the price). A long but healthy run therefore hit the ceiling at a few dollars of real spend. The first floor in the new unit, 500K, was set from that ratio and proved too tight: the first bug-scan under it read most of a ~160K-token codebase twice (four helper agents, then the main agent again) and hit it in 5.5 minutes. The floor is now 2M, and the `bug-scan` prompt starts from recently changed code and forbids re-reading what a helper already covered. `dead-code`, `test-coverage` and `deps-update` also shared an unbounded verify loop over a slow JS suite (bump → full suite → revert → repeat), so their prompts cap the work (≤20 removals, ≤5 bumps) and the verification (≤2–4 full-suite runs) and say to ship what is already green.

## Aborted runs

- **Accounted for.** A CLI reports its run total and cost only at the end, which never arrives after `cancel()`. The meter keeps the per-call counts and model while streaming and, when the total is missing, estimates from `agent.knownPrices` (`internal/agent/pricing.go`). Before this, aborted runs recorded `$0.00` and ~$30 was invisible to `MAX_DAILY_USD`.
- **Recorded.** Both abort paths (`ErrTimedOut`, `ErrTokenCapExceeded`) go through `pipeline.abortSweepTask`: record usage, record the **cooldown**, write a `run_history` row with status **`aborted`** (not `failed` — the run was healthy, we killed it), notify. Recording the cooldown is deliberate: an aborting task aborts again identically, so skipping it would re-burn the ceiling every cycle. `/sweep --force` is the escape hatch.
- **Salvaged.** `pipeline.salvageAbortedWork` commits any worktree changes, pushes, and opens a **draft** PR `<prefix>: <description> (partial)` whose body opens by saying the diff is **UNVERIFIED** (the agent never reached its build/test step). It carries the marker and `maintenance` label, so auto-iterate drives a cheap CI fix instead of a fresh full scan. The `run_history` row stays `aborted` but carries the PR URL.
- **Announced once per cycle.** A sweep sends no start messages, even with `VERBOSE_NOTIFICATIONS`. Each terminal outcome (PR opened, aborted, failed, blocked, no-change) goes into the cycle's `pipeline.sweepDigest`, and `sweepOnce` sends one message when every task it dispatched has finished: PRs first, then problems with their reason and any draft PR, then the no-change tasks on one line, then total tokens and cost. A cycle of six tasks used to send thirteen messages. The digest waits on its own `WaitGroup` inside a goroutine on the loop's, so shutdown still drains it, and it sends on `context.WithoutCancel` because the cycle's context may already be cancelled. A cycle where nothing reached an outcome (every task skipped for an open PR, say) sends nothing.

## Manual trigger

`/sweep` (Telegram), `noctra sweep` (CLI) and `POST /api/sweep` (dashboard, admin token) all funnel into `Pipeline.TriggerSweep`, which hands a `sweep.PlanOptions` to the **existing** `runSweepLoop` over the buffered `sweepNow` channel. The loop dispatches through its own `WaitGroup`, active-set and `MAX_CONCURRENT` accounting.

- A manual trigger never plans and dispatches inline: a second dispatcher beside the loop would bypass the worker-pool cap and double-run tasks.
- A manual sweep skips `MarkSwept`, so it never shifts the scheduled cadence. `PlanOptions.IgnoreCooldown` (`--force`) is the only way to re-run inside a cooldown. Budget pause still refuses it.
- `noctra sweep` is a thin HTTP client over the dashboard admin API, not a second sweeper — two processes planning against one state DB would double-dispatch and race on cooldowns.

## Config

| Env var | Default | Description |
|---------|---------|-------------|
| `SWEEP_ENABLED` | `false` | Enable the sweep scheduler |
| `SWEEP_SCHEDULE` | (empty) | 5-field cron (`sweep.ParseCron`, zero-dep); empty = use `SWEEP_INTERVAL`; invalid → warn + fall back. Cron mode waits for the next match |
| `SWEEP_INTERVAL` | `86400` | Seconds between cycles; fires immediately on startup |
| `SWEEP_MAX_TASKS` | `5` | Max tasks per run |
| `SWEEP_TIMEOUT_MINUTES` | `40` | Per-task wall-clock cap |
| `SWEEP_TASKS` | (all) | Comma-separated task names |
| `SWEEP_REPOS` | (all cloned) | `owner/name` or git URLs, resolved via `repo.ResolveDirect` (clone-on-demand); **replaces** `AllRepoPaths()` discovery; unresolvable entries warn and skip. `@branch` suffix pins the base (also on full URLs and scp `git@host:owner/name@staging`) |
