package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var noctraEnvKeys = []string{
	"DONE_STATE", "JIRA_IN_REVIEW_STATUS", "AUTO_RELEASE_LABEL", "DEFAULT_RELEASE_BUMP", "PLAN_CONFIRM", "PLAN_CONFIRM_LABEL",
	"AGENT_PLUGIN_PACKS", "AGENT_PLUGINS_EXTRA", "PLUGINS_DIR",
	"GITHUB_AUTH_MODE", "NOCTRA_AUTH_URL", "GITHUB_AUTH_DIR",
	"TICKET_SOURCE", "TICKET_SOURCES", "GITHUB_ISSUES_REPOS", "GITHUB_TRIGGER_LABEL",
	"LINEAR_API_KEY", "LINEAR_OAUTH_TOKEN", "LINEAR_TEAM_KEY", "TRIGGER_MODE", "TRIGGER_STATE",
	"TRIGGER_LABEL", "IN_REVIEW_STATE",
	"REPO_PATH", "MAIN_BRANCH",
	"MAX_CONCURRENT", "POLL_INTERVAL", "USE_AGENT_TEAMS",
	"MAX_DISPATCHES", "MAX_RETRIES", "AGENT_TIMEOUT_MINUTES",
	"TELEGRAM_ENABLED", "TELEGRAM_BOT_TOKEN", "TELEGRAM_CHAT_ID", "TELEGRAM_VERBOSE", "VERBOSE_NOTIFICATIONS",
	"GEMINI_MODE", "GEMINI_API_KEY", "GEMINI_MODEL", "MAX_REVIEW_RETRIES", "REVIEW_BACKEND", "REVIEW_MODEL",
	"REPOS_BASE", "WORKTREE_BASE", "LOG_DIR",
	"AUTO_ITERATE_PRS", "PR_TRIAGE", "MAX_PR_ITERATIONS", "PR_POLL_INTERVAL",
	"TRUSTED_REVIEWERS", "STATE_DB", "STATE_FILE",
	"MAX_DAILY_TOKENS", "MAX_DAILY_USD", "AGENT_MAX_TOKENS", "RATE_LIMIT_STRATEGY", "RATE_LIMIT_COOLDOWN",
	"AUTH_CHECK_SCHEDULE", "ENGLISH_VARIANT",
	"SWEEP_ENABLED", "SWEEP_SCHEDULE", "SWEEP_INTERVAL", "SWEEP_MAX_TASKS", "SWEEP_TIMEOUT_MINUTES", "SWEEP_TASKS",
}

func isolateEnv(t *testing.T) {
	t.Helper()
	for _, k := range noctraEnvKeys {
		t.Setenv(k, "")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoad_AppliesDefaultsAndOverrides(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_STATE="Backlog"
MAX_CONCURRENT="7"
POLL_INTERVAL="15"
AGENT_TIMEOUT_MINUTES="60"
`)

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.LinearAPIKey != "lin_xyz" {
		t.Errorf("LinearAPIKey: %q", cfg.LinearAPIKey)
	}
	if cfg.TriggerState != "Backlog" {
		t.Errorf("TriggerState: %q", cfg.TriggerState)
	}
	if cfg.MaxConcurrent != 7 {
		t.Errorf("MaxConcurrent: %d", cfg.MaxConcurrent)
	}
	if cfg.PollInterval.Seconds() != 15 {
		t.Errorf("PollInterval: %v", cfg.PollInterval)
	}
	if cfg.AgentTimeout.Minutes() != 60 {
		t.Errorf("AgentTimeout: %v", cfg.AgentTimeout)
	}

	if cfg.LinearTeamKey != DefaultLinearTeamKey {
		t.Errorf("LinearTeamKey: %q", cfg.LinearTeamKey)
	}
	if cfg.InReviewState != DefaultInReviewState {
		t.Errorf("InReviewState: %q", cfg.InReviewState)
	}
	if cfg.MainBranch != DefaultMainBranch {
		t.Errorf("MainBranch: %q", cfg.MainBranch)
	}
}

func TestLoad_PerRunTokenCeilingAndSweepTimeout(t *testing.T) {
	isolateEnv(t)

	t.Run("defaults", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.AgentMaxTokens != 0 {
			t.Errorf("AgentMaxTokens default: got %d, want 0 (off)", cfg.AgentMaxTokens)
		}
		if cfg.SweepTimeout != DefaultSweepTimeout {
			t.Errorf("SweepTimeout default: got %v, want %v", cfg.SweepTimeout, DefaultSweepTimeout)
		}
	})

	t.Run("overrides", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
AGENT_MAX_TOKENS="5000000"
SWEEP_TIMEOUT_MINUTES="10"
`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.AgentMaxTokens != 5_000_000 {
			t.Errorf("AgentMaxTokens: got %d, want 5000000", cfg.AgentMaxTokens)
		}
		if cfg.SweepTimeout != 10*time.Minute {
			t.Errorf("SweepTimeout: got %v, want 10m", cfg.SweepTimeout)
		}
	})
}

func TestLoad_VerboseNotifications(t *testing.T) {
	isolateEnv(t)

	t.Run("default false when absent", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.VerboseNotifications {
			t.Errorf("VerboseNotifications should default to false")
		}
	})

	t.Run("reads true from .env", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
VERBOSE_NOTIFICATIONS="true"
`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.VerboseNotifications {
			t.Errorf("VerboseNotifications should be true when .env says true")
		}
	})

	t.Run("honors deprecated TELEGRAM_VERBOSE alias", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TELEGRAM_VERBOSE="true"
`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if !cfg.VerboseNotifications {
			t.Errorf("deprecated TELEGRAM_VERBOSE=true should still enable VerboseNotifications")
		}
	})

	t.Run("new key wins over deprecated alias", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
VERBOSE_NOTIFICATIONS="false"
TELEGRAM_VERBOSE="true"
`)
		cfg, err := Load(dir)
		if err != nil {
			t.Fatalf("Load: %v", err)
		}
		if cfg.VerboseNotifications {
			t.Errorf("VERBOSE_NOTIFICATIONS=false should override TELEGRAM_VERBOSE=true")
		}
	})
}

func TestValidate_RequiresLinearKey(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY=""
REPO_PATH="`+initBareRepo(t)+`"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "LINEAR_API_KEY") {
		t.Fatalf("expected LINEAR_API_KEY error, got %v", err)
	}
}

func TestValidate_OAuthTokenSatisfiesLinearAuth(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY=""
LINEAR_OAUTH_TOKEN="lin_oauth_app_token"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.LinearOAuthToken != "lin_oauth_app_token" {
		t.Errorf("LinearOAuthToken: got %q", cfg.LinearOAuthToken)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("OAuth-token-only setup should validate, got: %v", err)
	}
}

func TestValidate_AllowsDirectiveOnlySetup(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("directive-only setup should validate, got: %v", err)
	}
}

func TestValidate_PassesWithRepoPathFallback(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	bare := initBareRepo(t)
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
REPO_PATH="`+bare+`"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidate_RejectsNonGitRepoPath(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	notARepo := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
REPO_PATH="`+notARepo+`"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "not a git repository") {
		t.Fatalf("expected not-a-git-repo error, got %v", err)
	}
}

func TestLoad_AutoIterateDefaults(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.AutoIteratePRs {
		t.Errorf("AutoIteratePRs should default to false")
	}
	if !cfg.PRTriage {
		t.Errorf("PRTriage should default to true")
	}
	if cfg.MaxPRIterations != DefaultMaxPRIterations {
		t.Errorf("MaxPRIterations: got %d, want %d", cfg.MaxPRIterations, DefaultMaxPRIterations)
	}
	if cfg.PRPollInterval != DefaultPRPollInterval {
		t.Errorf("PRPollInterval: got %v, want %v", cfg.PRPollInterval, DefaultPRPollInterval)
	}
	if cfg.TrustedReviewers != nil {
		t.Errorf("TrustedReviewers should default to nil (= humans only), got %v", cfg.TrustedReviewers)
	}
	if cfg.StateFile == "" {
		t.Error("StateFile should have a default path")
	}
	if cfg.StateDB == "" {
		t.Error("StateDB should have a default path")
	}
	if !strings.HasSuffix(cfg.StateDB, filepath.Join(".noctra", "state.db")) {
		t.Errorf("StateDB = %q, want default under .noctra/state.db", cfg.StateDB)
	}
}

func TestLoad_TrustedReviewersParsesCSV(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
TRUSTED_REVIEWERS="gemini-code-assist, coderabbit,humanreviewer"
AUTO_ITERATE_PRS="true"
PR_TRIAGE="false"
MAX_PR_ITERATIONS="5"
PR_POLL_INTERVAL="60"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !cfg.AutoIteratePRs {
		t.Error("AutoIteratePRs should be true")
	}
	if cfg.PRTriage {
		t.Error("PR_TRIAGE=false should turn triage off")
	}
	if cfg.MaxPRIterations != 5 {
		t.Errorf("MaxPRIterations: got %d", cfg.MaxPRIterations)
	}
	if cfg.PRPollInterval != 60*time.Second {
		t.Errorf("PRPollInterval: got %v", cfg.PRPollInterval)
	}
	want := []string{"gemini-code-assist", "coderabbit", "humanreviewer"}
	if len(cfg.TrustedReviewers) != len(want) {
		t.Fatalf("TrustedReviewers length: got %d, want %d (%v)", len(cfg.TrustedReviewers), len(want), cfg.TrustedReviewers)
	}
	for i, w := range want {
		if cfg.TrustedReviewers[i] != w {
			t.Errorf("TrustedReviewers[%d]: got %q, want %q", i, cfg.TrustedReviewers[i], w)
		}
	}
}

func TestDefaultConfigDir(t *testing.T) {
	dir := DefaultConfigDir()
	if dir == "" {
		t.Fatal("DefaultConfigDir returned empty string")
	}
	if !strings.HasSuffix(dir, ".noctra") {
		t.Errorf("DefaultConfigDir = %q, want suffix .noctra", dir)
	}
}

func TestLoad_LogDirDefaultsToLogs(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := filepath.Join(dir, "logs")
	if cfg.LogDir != want {
		t.Errorf("LogDir = %q, want %q", cfg.LogDir, want)
	}
}

func TestLoad_TriggerModeDefaultsToState(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TriggerMode != "state" {
		t.Errorf("TriggerMode: got %q, want \"state\"", cfg.TriggerMode)
	}
	if cfg.TriggerLabel != "" {
		t.Errorf("TriggerLabel should default to empty, got %q", cfg.TriggerLabel)
	}
}

func TestLoad_TriggerModeLabel(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="label"
TRIGGER_LABEL="noctra"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TriggerMode != "label" {
		t.Errorf("TriggerMode: got %q, want \"label\"", cfg.TriggerMode)
	}
	if cfg.TriggerLabel != "noctra" {
		t.Errorf("TriggerLabel: got %q, want \"noctra\"", cfg.TriggerLabel)
	}
}

func TestLoad_TriggerModeCaseInsensitive(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="Label"
TRIGGER_LABEL="noctra"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TriggerMode != "label" {
		t.Errorf("TriggerMode should be lowercased, got %q", cfg.TriggerMode)
	}
}

func TestValidate_LabelModeRequiresTriggerLabel(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="label"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "TRIGGER_LABEL") {
		t.Fatalf("expected TRIGGER_LABEL error, got %v", err)
	}
}

func TestValidate_LabelModePassesWithLabel(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="label"
TRIGGER_LABEL="noctra"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestValidate_InvalidTriggerModeRejected(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="magic"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "TRIGGER_MODE") {
		t.Fatalf("expected TRIGGER_MODE error, got %v", err)
	}
}

func TestValidate_StateModeDoesNotRequireTriggerLabel(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
TRIGGER_MODE="state"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass in state mode without TRIGGER_LABEL: %v", err)
	}
}

func TestLoad_AgentBackendDefaultsToClaude(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AgentBackend != "claude" {
		t.Errorf("AgentBackend: got %q, want \"claude\"", cfg.AgentBackend)
	}
	if cfg.AgentCLI() != "claude" {
		t.Errorf("AgentCLI: got %q, want \"claude\"", cfg.AgentCLI())
	}
	if got := cfg.RequiredCLIs(); got[len(got)-1] != "claude" {
		t.Errorf("RequiredCLIs should end with the agent CLI, got %v", got)
	}
}

func TestLoad_GeminiModeDefaultsToAPI(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GeminiMode != DefaultGeminiMode {
		t.Errorf("GeminiMode: got %q, want %q", cfg.GeminiMode, DefaultGeminiMode)
	}
}

func TestLoad_GeminiModeLowercased(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
GEMINI_MODE="CLI"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.GeminiMode != "cli" {
		t.Errorf("GeminiMode should be lowercased, got %q", cfg.GeminiMode)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass with cli mode: %v", err)
	}
}

func TestValidate_RejectsUnknownGeminiMode(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
GEMINI_MODE="other"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "GEMINI_MODE") {
		t.Fatalf("expected GEMINI_MODE error, got %v", err)
	}
}

func TestLoad_AgentBackendCodexLowercased(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
AGENT_BACKEND="Codex"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AgentBackend != "codex" {
		t.Errorf("AgentBackend should be lowercased, got %q", cfg.AgentBackend)
	}
	if cfg.AgentCLI() != "codex" {
		t.Errorf("AgentCLI: got %q, want \"codex\"", cfg.AgentCLI())
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass with codex backend: %v", err)
	}
}

func TestLoad_AgentBackendCopilotLowercased(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
AGENT_BACKEND="Copilot"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.AgentBackend != "copilot" {
		t.Errorf("AgentBackend should be lowercased, got %q", cfg.AgentBackend)
	}
	if cfg.AgentCLI() != "copilot" {
		t.Errorf("AgentCLI: got %q, want \"copilot\"", cfg.AgentCLI())
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass with copilot backend: %v", err)
	}
}

func TestValidate_InvalidAgentBackendRejected(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
AGENT_BACKEND="gemini"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	err = cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "AGENT_BACKEND") {
		t.Fatalf("expected AGENT_BACKEND error, got %v", err)
	}
}

func TestAllCandidateCLIs_ContainsAllBackends(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	clis := cfg.AllCandidateCLIs()
	want := map[string]bool{"git": false, "gh": false, "claude": false, "codex": false, "copilot": false}
	for _, c := range clis {
		if _, ok := want[c]; ok {
			want[c] = true
		}
	}
	for k, found := range want {
		if !found {
			t.Errorf("AllCandidateCLIs() missing %q", k)
		}
	}
	seen := map[string]bool{}
	for _, c := range clis {
		if seen[c] {
			t.Errorf("AllCandidateCLIs() has duplicate %q", c)
		}
		seen[c] = true
	}
}

func initBareRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestMigrateLegacyPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	if err := os.MkdirAll(filepath.Join(home, ".nightshift", "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nightshift", ".env"), []byte("X=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".nightshift-worktrees"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".nightshift-state.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(home, ".nightshift-repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".noctra-repos"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".noctra-repos", "keep"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}

	MigrateLegacyPaths()

	if b, err := os.ReadFile(filepath.Join(home, ".noctra", ".env")); err != nil || string(b) != "X=1" {
		t.Errorf("config dir not migrated: %v / %q", err, b)
	}
	if _, err := os.Stat(filepath.Join(home, ".nightshift")); !os.IsNotExist(err) {
		t.Errorf("old config dir should be gone, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".noctra-worktrees")); err != nil {
		t.Errorf("worktrees not migrated: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".noctra-state.json")); err != nil {
		t.Errorf("state file not migrated: %v", err)
	}

	if _, err := os.Stat(filepath.Join(home, ".noctra-repos", "keep")); err != nil {
		t.Errorf("existing .noctra-repos was clobbered: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".nightshift-repos")); err != nil {
		t.Errorf("old .nightshift-repos should remain when target exists: %v", err)
	}

	MigrateLegacyPaths()
	if b, err := os.ReadFile(filepath.Join(home, ".noctra", ".env")); err != nil || string(b) != "X=1" {
		t.Errorf("second migration disturbed state: %v / %q", err, b)
	}
}

func TestLoad_BudgetDefaults(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.MaxDailyTokens != 0 {
		t.Errorf("MaxDailyTokens: got %d, want 0 (unlimited)", cfg.MaxDailyTokens)
	}
	if cfg.MaxDailyUSD != 0 {
		t.Errorf("MaxDailyUSD: got %f, want 0 (unlimited)", cfg.MaxDailyUSD)
	}
	if cfg.RateLimitStrategy != DefaultRateLimitStrategy {
		t.Errorf("RateLimitStrategy: got %q, want %q", cfg.RateLimitStrategy, DefaultRateLimitStrategy)
	}
	if cfg.RateLimitCooldown != DefaultRateLimitCooldown {
		t.Errorf("RateLimitCooldown: got %v, want %v", cfg.RateLimitCooldown, DefaultRateLimitCooldown)
	}
}

func TestLoad_BudgetFromEnv(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
MAX_DAILY_TOKENS="5000000"
MAX_DAILY_USD="50.00"
RATE_LIMIT_STRATEGY="shutdown"
RATE_LIMIT_COOLDOWN="900"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.MaxDailyTokens != 5000000 {
		t.Errorf("MaxDailyTokens: got %d, want 5000000", cfg.MaxDailyTokens)
	}
	if cfg.MaxDailyUSD != 50.0 {
		t.Errorf("MaxDailyUSD: got %f, want 50.0", cfg.MaxDailyUSD)
	}
	if cfg.RateLimitStrategy != "shutdown" {
		t.Errorf("RateLimitStrategy: got %q, want %q", cfg.RateLimitStrategy, "shutdown")
	}
	if cfg.RateLimitCooldown != 900*time.Second {
		t.Errorf("RateLimitCooldown: got %v, want %v", cfg.RateLimitCooldown, 900*time.Second)
	}
}

func TestValidate_RateLimitStrategyPause(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
RATE_LIMIT_STRATEGY="pause"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass with pause strategy: %v", err)
	}
}

func TestValidate_RateLimitStrategyShutdown(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
RATE_LIMIT_STRATEGY="shutdown"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("validate should pass with shutdown strategy: %v", err)
	}
}

func TestValidate_InvalidRateLimitStrategyRejected(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
RATE_LIMIT_STRATEGY="explode"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = cfg.Validate()
	if err == nil || !strings.Contains(err.Error(), "RATE_LIMIT_STRATEGY") {
		t.Fatalf("expected RATE_LIMIT_STRATEGY error, got %v", err)
	}
}

func TestLoad_RateLimitStrategyCaseInsensitive(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"
RATE_LIMIT_STRATEGY="Shutdown"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.RateLimitStrategy != "shutdown" {
		t.Errorf("RateLimitStrategy should be lowercased, got %q", cfg.RateLimitStrategy)
	}
}

func TestLoad_SweepDefaults(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.SweepEnabled {
		t.Errorf("SweepEnabled should default to false")
	}
	if cfg.SweepSchedule != "" {
		t.Errorf("SweepSchedule should default to empty, got %q", cfg.SweepSchedule)
	}
	if cfg.SweepInterval != DefaultSweepInterval {
		t.Errorf("SweepInterval: got %v, want %v", cfg.SweepInterval, DefaultSweepInterval)
	}
	if cfg.SweepMaxTasks != DefaultSweepMaxTasks {
		t.Errorf("SweepMaxTasks: got %d, want %d", cfg.SweepMaxTasks, DefaultSweepMaxTasks)
	}
	if cfg.SweepTasks != nil {
		t.Errorf("SweepTasks should default to nil (= all), got %v", cfg.SweepTasks)
	}
}

func TestLoad_SweepFromEnv(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
SWEEP_ENABLED="true"
SWEEP_SCHEDULE="0 2 * * *"
SWEEP_INTERVAL="43200"
SWEEP_MAX_TASKS="3"
SWEEP_TASKS="lint-cleanup,dead-code"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !cfg.SweepEnabled {
		t.Error("SweepEnabled should be true")
	}
	if cfg.SweepSchedule != "0 2 * * *" {
		t.Errorf("SweepSchedule: got %q", cfg.SweepSchedule)
	}
	if cfg.SweepInterval != 43200*time.Second {
		t.Errorf("SweepInterval: got %v", cfg.SweepInterval)
	}
	if cfg.SweepMaxTasks != 3 {
		t.Errorf("SweepMaxTasks: got %d", cfg.SweepMaxTasks)
	}
	want := []string{"lint-cleanup", "dead-code"}
	if len(cfg.SweepTasks) != len(want) {
		t.Fatalf("SweepTasks length: got %d, want %d (%v)", len(cfg.SweepTasks), len(want), cfg.SweepTasks)
	}
	for i, w := range want {
		if cfg.SweepTasks[i] != w {
			t.Errorf("SweepTasks[%d]: got %q, want %q", i, cfg.SweepTasks[i], w)
		}
	}
}

func TestLoad_GitHubAuthSettings(t *testing.T) {
	isolateEnv(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\n")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GitHubAuthMode != "auto" || cfg.AuthServiceURL != DefaultAuthServiceURL {
		t.Errorf("defaults: mode=%q url=%q", cfg.GitHubAuthMode, cfg.AuthServiceURL)
	}
	if cfg.GitHubAuthDir != filepath.Join(DefaultConfigDir(), "github") {
		t.Errorf("auth dir default: %q", cfg.GitHubAuthDir)
	}

	writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\nGITHUB_AUTH_MODE=\"Token\"\nNOCTRA_AUTH_URL=\"https://auth.example.test/\"\n")
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GitHubAuthMode != "token" || cfg.AuthServiceURL != "https://auth.example.test" {
		t.Errorf("overrides: mode=%q url=%q", cfg.GitHubAuthMode, cfg.AuthServiceURL)
	}

	cfg.GitHubAuthMode = "sometimes"
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "GITHUB_AUTH_MODE") {
		t.Errorf("invalid mode should fail validation, got %v", err)
	}
}

func TestLoad_AuthCheckSchedule(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthCheckSchedule != DefaultAuthCheckSchedule {
		t.Errorf("AuthCheckSchedule default: got %q, want %q", cfg.AuthCheckSchedule, DefaultAuthCheckSchedule)
	}

	writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\nAUTH_CHECK_SCHEDULE=\"OFF\"")
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AuthCheckSchedule != "" {
		t.Errorf("AUTH_CHECK_SCHEDULE=off should disable the check, got %q", cfg.AuthCheckSchedule)
	}
}

func TestLoad_EnglishVariant(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `LINEAR_API_KEY="lin_xyz"`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnglishVariant != "british" {
		t.Errorf("EnglishVariant default: got %q, want british", cfg.EnglishVariant)
	}

	writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\nENGLISH_VARIANT=\" American \"")
	cfg, err = Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EnglishVariant != "american" {
		t.Errorf("EnglishVariant: got %q, want american", cfg.EnglishVariant)
	}
}

func TestValidate_RejectsUnknownEnglishVariant(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\nENGLISH_VARIANT=\"australian\"")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "ENGLISH_VARIANT") {
		t.Fatalf("expected ENGLISH_VARIANT error, got %v", err)
	}
}

func TestLoad_PluginSettings(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
AGENT_PLUGIN_PACKS="Engineering, frontend"
AGENT_PLUGINS_EXTRA="acme/skills@`+strings.Repeat("a", 40)+`"
PLUGINS_DIR="/srv/plugins"
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !slices.Equal(cfg.PluginPacks, []string{"engineering", "frontend"}) {
		t.Errorf("PluginPacks = %v", cfg.PluginPacks)
	}
	if len(cfg.PluginsExtra) != 1 || cfg.PluginsDir != "/srv/plugins" {
		t.Errorf("PluginsExtra = %v, PluginsDir = %q", cfg.PluginsExtra, cfg.PluginsDir)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
}

func TestValidate_RejectsBadPluginSettings(t *testing.T) {
	for name, line := range map[string]string{
		"unknown pack":   `AGENT_PLUGIN_PACKS="mobile"`,
		"unpinned extra": `AGENT_PLUGINS_EXTRA="acme/skills@main"`,
	} {
		t.Run(name, func(t *testing.T) {
			isolateEnv(t)
			dir := t.TempDir()
			writeFile(t, filepath.Join(dir, ".env"), "LINEAR_API_KEY=\"lin_xyz\"\n"+line+"\n")
			cfg, err := Load(dir)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if err := cfg.Validate(); err == nil {
				t.Fatal("Validate accepted bad plugin settings")
			}
		})
	}
}

func TestEnvDefaults_MatchWhatLoadFallsBackTo(t *testing.T) {
	isolateEnv(t)

	var b strings.Builder
	for key, val := range EnvDefaults() {
		b.WriteString(key + `="` + val + "\"\n")
	}
	withDefaults := t.TempDir()
	writeFile(t, filepath.Join(withDefaults, ".env"), b.String())

	explicit, err := Load(withDefaults)
	if err != nil {
		t.Fatalf("Load with defaults written out: %v", err)
	}
	implicit, err := Load(t.TempDir())
	if err != nil {
		t.Fatalf("Load with no .env: %v", err)
	}
	for _, cfg := range []*Config{explicit, implicit} {
		cfg.ScriptDir, cfg.EnvFile, cfg.LogDir = "", "", ""
	}
	if !reflect.DeepEqual(explicit, implicit) {
		t.Errorf("writing EnvDefaults out changes the loaded config:\nexplicit: %+v\nimplicit: %+v", explicit, implicit)
	}
}

func TestEnvDefaults_CoverEverySettingWithAFixedDefault(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "config.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	exempt := map[string]string{
		"TICKET_SOURCE":    "deprecated alias of TICKET_SOURCES",
		"TELEGRAM_VERBOSE": "deprecated alias of VERBOSE_NOTIFICATIONS",
	}
	defaults := EnvDefaults()
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 3 {
			return true
		}
		fn, ok := call.Fun.(*ast.Ident)
		if !ok || !strings.HasPrefix(fn.Name, "get") {
			return true
		}
		lit, ok := call.Args[1].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		key, _ := strconv.Unquote(lit.Value)
		if _, skip := exempt[key]; skip || !hasFixedDefault(call.Args[2]) {
			return true
		}
		if _, ok := defaults[key]; !ok {
			t.Errorf("%s has a fixed default in config.Load but no EnvDefaults entry, so `noctra config get %s` reports it unset", key, key)
		}
		return true
	})
}

func hasFixedDefault(arg ast.Expr) bool {
	if lit, ok := arg.(*ast.BasicLit); ok && lit.Kind == token.STRING && lit.Value == `""` {
		return false
	}
	isPath := false
	ast.Inspect(arg, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok && sel.Sel.Name == "Join" {
			isPath = true
		}
		return !isPath
	})
	return !isPath
}

func TestLoad_AgentModelsPerBackend(t *testing.T) {
	isolateEnv(t)

	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
CLAUDE_MODEL="claude-sonnet-5-5"
CODEX_MODEL=" gpt-5.5 "
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for backend, want := range map[string]string{"claude": "claude-sonnet-5-5", "codex": "gpt-5.5", "copilot": "", "antigravity": ""} {
		if got := cfg.ModelFor(backend); got != want {
			t.Errorf("ModelFor(%q) = %q, want %q", backend, got, want)
		}
	}
}

func TestLoad_LightModelsPerBackend(t *testing.T) {
	isolateEnv(t)
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, ".env"), `
LINEAR_API_KEY="lin_xyz"
CODEX_LIGHT_MODEL=" gpt-5.6-luna "
`)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.LightModelFor("codex"); got != "gpt-5.6-luna" {
		t.Errorf("LightModelFor(codex) = %q", got)
	}
	if got := cfg.LightModelFor("claude"); got != "" {
		t.Errorf("LightModelFor(claude) = %q, want empty so the built-in default applies", got)
	}
}

func TestValidate_ReviewBackend(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"gemini":      "",
		"claude":      "",
		"codex":       "",
		"copilot":     "",
		"antigravity": "REVIEW_BACKEND=antigravity is not supported",
		"gpt":         "REVIEW_BACKEND must be",
	}
	for backend, wantErr := range cases {
		cfg := &Config{ReviewBackend: backend}
		err := strings.Join(cfg.reviewBackendErrors(), "\n")
		if wantErr == "" && err != "" {
			t.Errorf("REVIEW_BACKEND=%q: unexpected error %q", backend, err)
		}
		if wantErr != "" && !strings.Contains(err, wantErr) {
			t.Errorf("REVIEW_BACKEND=%q: error %q, want %q", backend, err, wantErr)
		}
	}
}
