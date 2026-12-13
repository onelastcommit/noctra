---
name: agent-backends
description: Use when adding or changing a coding-agent backend (AGENT_BACKEND claude/codex/copilot/antigravity) — CLI invocation flags, rate-limit detection, per-backend auth and environment, or the required-CLI checks.
---

# Coding-agent backends (`AGENT_BACKEND`)

The runner is pluggable behind `agent.Backend`: `claude` (default), `codex`, `copilot`, `antigravity`. `agent.New(name)` returns the implementation; the `Pipeline` holds the default instance, and a ticket's backend label (or, when iterating, the PR's cursor or label) can pick another per run (`resolveBackend`, `resolveIterateBackend`).

Almost everything in `internal/agent` is **shared**: the runner (`runCLI`), token accounting and the per-run cap (`usageMeter`), the prompt builders (`BuildPrompt`, `BuildFixPrompt`), `BlockedLine` (keys off the `BLOCKED:` line our prompt asks for), the log_offset helpers and `ExtractSummary`. Put new agent logic there. A backend file only translates its CLI:

1. **Invocation** — `claudeStreamArgs` (`claude --print --output-format stream-json --verbose`), `codexArgs` (`codex exec --dangerously-bypass-approvals-and-sandbox <prompt>`), `copilotArgs` (`copilot --allow-all-tools --no-ask-user --output-format json -p <prompt>`), `antigravityArgs` (`agy --dangerously-skip-permissions --output-format stream-json --print <prompt>`). Every backend runs through `runCLI` (timeout → `ErrTimedOut`, DEBUG header, stderr streamed live) with a `streamParser` that turns its JSON events into tool lines, the final answer, diagnostics and usage. Codex runs `exec --json`: its plain output reports one token total with cached input folded in.

**Usage.** A parser hands each model call's tokens to the shared `usageMeter` as a `tokenCount` (uncached input, cache writes, cache reads, output), and the CLI's own run total through `final`. The meter counts a call once per ID, leaves cache reads out of every token total, cancels the run when `AGENT_MAX_TOKENS` is crossed (`ErrTokenCapExceeded`), prefers the CLI's totals and cost, and otherwise prices the counts from `knownPrices`. A model without listed prices gets no estimate rather than a guess. Each CLI reports differently, and getting the mapping wrong is how cache reads used to be counted:

| Backend | Per call (cap works mid-run) | Run total | Cache reads |
|---|---|---|---|
| Claude | `assistant` events, one per content block, repeating the message's usage: keyed by `message.id` | `result.usage`, plus `total_cost_usd` | separate field |
| Copilot | `assistant.usage`, keyed by `apiCallId` (ephemeral; documented, not yet seen from the CLI) | none | inside `inputTokens`, with cache writes |
| Antigravity | `step_update.usage`, keyed by `step_index` | `result.usage` | separate, not in `input_tokens` |
| Codex | none, so the cap can't stop a run mid-turn and the timeout bounds it | `turn.completed.usage`, summed over turns | inside `input_tokens` |

The model comes from the usage events, Claude's `result.modelUsage`, or for Codex `RunOptions.Model`, else the top-level `model` in `$CODEX_HOME/config.toml`, since `--json` drops the session header.

**Model choice.** `<BACKEND>_MODEL` (`config.ModelEnvKey`) sets each backend's model. `p.runAgent` fills `RunOptions.Model` from `cfg.ModelFor(backend.Name())` only when the caller left it empty, so a light model still wins. `<BACKEND>_LIGHT_MODEL` (`config.LightModelEnvKey`) sets the model for short tool-less runs; `p.lightModel` falls back to `agent.DefaultLightModel`, which names only Claude's `haiku`, because Codex and Copilot model IDs change with the account and plan. It is keyed by backend so a `CLAUDE_MODEL` never reaches a ticket labelled `agent:codex`.

**Quick, tool-less runs.** `RunOptions.Model` and `RunOptions.NoTools` serve PR triage, the agent review gate (`REVIEW_BACKEND`) and lessons (`pipeline.textRun`). `NoTools` swaps each CLI's auto-approval for a mode with no tools at all, because those prompts carry untrusted comment text or diffs. Each was verified against a "read this file" injection:
- Claude: `--tools "" --strict-mcp-config`. Without the latter, user MCP servers stay loaded (and a Haiku answer cost ~$0.19 instead of ~$0.002).
- Codex: `--ignore-user-config` (drops user MCP servers and plugins), `--disable` for its shell, exec, apps, plugins, browser, computer-use and image features (`codexToolFeatures`), `web_search="disabled"`, plus `--sandbox read-only --skip-git-repo-check`. A read-only sandbox alone still lets the shell read any file.
- Copilot: `--available-tools=noctra-no-tools`, an allow-list naming a tool that doesn't exist, plus `--disable-builtin-mcps`. Merely dropping `--allow-all-tools` still lets `view` read files and MCP tools run.
- Antigravity: no verified mode. Headless runs refuse commands and file reads, but `read_url_content` still fetches URLs, so `agent.NoToolsSupported` excludes it and its PRs engage directly.

`p.runAgent` skips plugins for `NoTools` runs.

**Log layout.** Each run's log entry ends with a `[noctra] agent response:` block (`agent.ResponseHeader`) holding only the agent's final answer; transcripts, stream events, stderr and abort notes go above it. When the agent omits the summary markers, `ExtractSummary` reads only the last response block, so nothing else can reach a PR description. Each parser picks the answer out (Claude's `result`, Copilot's `phase: final_answer`, Antigravity's `result`, Codex's last `agent_message`) and keeps only failure events as diagnostics. `runCLI` keeps no copy of the raw stream: a long run's transcript would otherwise sit in memory for every concurrent run.

**Tool lines.** Every tool call is logged live as one `[tool] <name>: <detail>` line (`agent.ToolLinePrefix`, `toolCallLine`), the detail being the command, path, pattern or URL, collapsed to one line and capped at 200 characters. Claude reads `tool_use` blocks, Copilot `tool.execution_start`, Antigravity tool `step_update`s, Codex any item that is not a message, reasoning or error (`command_execution`, `file_change`, `mcp_tool_call`…), once per item ID. `HasRateLimit` and `AuthFailureLine` skip tool lines (`withoutToolLines`), or a failed run whose agent ran `grep "rate limit"` would be treated as rate-limited.
2. **Rate-limit parsing** — one shared `agent.HasRateLimit` covers every CLI's wording (`rate limit`, `rate_limit_exceeded`, `usage limit`, `quota`, `RESOURCE_EXHAUSTED`, `too many requests`). Extend that pattern rather than adding a per-backend one: a phrase one CLI uses today another adopts tomorrow.

A new backend implements `Backend`, registers its name in `agent.New`, and adds its CLI to the `config.agentCLIs` map (`config.RequiredCLIs` builds the required set: it is `git` + `gh` + the selected agent CLI; `CheckCLIs`, `doctor` and the wizard surface it).

## Per-backend quirks

- **Antigravity:** unlike Claude's boolean `--print` (prompt passed via `-p`), `agy`'s `--print`/`--prompt`/`-p` is a **string flag whose value is the prompt**. The auto-approve flag must precede it and the prompt must be the very next token, or `agy` swallows the next flag as its prompt and improvises. Auth is a one-time `agy login` (Google AI Pro; `--no-browser` prints a URL and takes the code back, for SSH hosts). `agy login --status` exits 0 when signed in, and backs both the daily auth check and `doctor`. Usage events report `thinking_tokens` separately, but they are already inside `output_tokens` (`total_tokens` = input + output), so the parser leaves them out. Not in the Docker image: it is a ~280 MB native binary outside npm.
- **Codex:** one-time `codex login` on the host, or `OPENAI_API_KEY`.
- **Copilot:** headless (e.g. under systemd) the CLI does **not** read gh's credential store; it only checks `COPILOT_GITHUB_TOKEN`/`GH_TOKEN`/`GITHUB_TOKEN`. `copilotEnv` (`agent/copilot.go`) bridges this: unless `COPILOT_GITHUB_TOKEN` is already set, it takes `GH_TOKEN`/`GITHUB_TOKEN` or else mints one via `gh auth token`, and injects it as `COPILOT_GITHUB_TOKEN`. Copilot **rejects classic PATs** (`ghp_`), so the bridge skips them with a warning — gh must hold an OAuth token (`gho_`, from the `gh auth login` web flow) or a fine-grained PAT, or use `copilot /login`. Requires **Node 22+** (the Docker image ships Node 24). In GitHub App mode see the [`github-identity`](../github-identity/SKILL.md) skill for `COPILOT_GITHUB_TOKEN`.
- **Claude:** every run streams `--output-format stream-json`; see the [`sweeps`](../sweeps/SKILL.md) skill for the token cap and cost estimation on abort.

The model a run used is read back per backend for PR footers; the [`naming`](../naming/SKILL.md) skill covers where each backend's model comes from.

## Plugins

`AGENT_PLUGIN_PACKS` loads curated skills into every run (`internal/plugins`). `noctra setup` installs them right after writing `.env` (`setup.setUpPlugins`), `Pipeline.installPlugins` re-checks them at every start (instant when nothing changed), and `p.runAgent` puts their directories in `RunOptions.PluginDirs`, so a backend only decides how to deliver them:

- **Claude:** one `--plugin-dir <dir>` per plugin, before `-p`, added to `claudeStreamArgs` by `claudePluginArgs`. Skills appear namespaced as `noctra-<plugin>:<skill>`.
- **Codex, Copilot, Antigravity:** `defer stageSkills(opts)()` at the top of `Run` copies the skills into the worktree's `.agents/skills/` and removes them when the run ends.

A new backend must do one of the two; if it reads neither, its runs silently get no skills. Catalogue rules:

- The catalogue is data, not code: `internal/plugins/catalog.json`, embedded with `//go:embed`. Each plugin's repo, commit and licence appear once in its `plugins` map; packs refer to plugins by name. The private `onelastcommit/supervisor` repo bumps those commits with a reviewed PR, so keep that shape stable.
- Pin a full SHA and list skills explicitly. A skill at a repo's root sets `Name` and `Only` (humanizer).
- Take only self-contained skills: no `../` references, no `${CLAUDE_PLUGIN_ROOT}`, no instructions fetched from a moving branch at run time (Vercel's Web Design Guidelines was deferred for this).
- Leave out anything that waits for a human or downloads code at run time. impeccable ships without its `scripts/` launcher; its skill falls back to reading project files.
- A skill that drives a runtime declares `Requires` (webapp-testing needs Python Playwright with Chromium), so a host without it gets a warning instead of an agent installing it mid-run.
- Exclude files a coding agent could mistake for repository instructions, such as an `AGENTS.md` inside a skill folder.
- Packs that don't depend on the stack (`security`, `content`) are `Optional`; the wizard asks about them separately.
