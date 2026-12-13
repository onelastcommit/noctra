package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestModelDisplayName(t *testing.T) {
	cases := map[string]string{
		"claude-opus-5-5":            "Opus 5.5",
		"claude-opus-5-5[1m]":        "Opus 5.5",
		"claude-fable-5-1":           "Fable 5.1",
		"claude-sonnet-5-5":          "Sonnet 5.5",
		"claude-haiku-4-5-20251001":  "Haiku 4.5",
		"claude-opus-4-20250514":     "Opus 4",
		"Claude-Opus-5-5":            "Opus 5.5",
		"claude-3-5-sonnet-20241022": "claude-3-5-sonnet-20241022",
		"gpt-5.5":                    "GPT-5.5",
		"gpt-5.1-codex":              "GPT-5.1-codex",
		"":                           "",
		"  ":                         "",
	}
	for id, want := range cases {
		if got := ModelDisplayName(id); got != want {
			t.Errorf("ModelDisplayName(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestRunnerLabel(t *testing.T) {
	if got := RunnerLabel("Claude Code", "claude-opus-5-5[1m]"); got != "Claude Code (Opus 5.5)" {
		t.Errorf("got %q", got)
	}
	if got := RunnerLabel("Codex", ""); got != "Codex" {
		t.Errorf("unknown model must leave the label alone, got %q", got)
	}
}

func TestPrimaryModel_PicksTheModelThatDidTheWork(t *testing.T) {
	got := primaryModel(map[string]modelShare{
		"claude-haiku-4-5-20251001": {CostUSD: 0.01, OutputTokens: 900},
		"claude-opus-5-5[1m]":       {CostUSD: 0.40, OutputTokens: 300},
	})
	if got != "claude-opus-5-5[1m]" {
		t.Errorf("got %q", got)
	}
	got = primaryModel(map[string]modelShare{
		"claude-haiku-4-5-20251001": {OutputTokens: 10},
		"claude-opus-5-5":           {OutputTokens: 900},
	})
	if got != "claude-opus-5-5" {
		t.Errorf("without costs, output tokens decide: got %q", got)
	}
	if primaryModel(nil) != "" {
		t.Error("empty usage should give no model")
	}
}

func fakeClaude(t *testing.T, events string) RunOptions {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), []byte(events), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\ncat " + filepath.Join(dir, "events.jsonl") + "\n"
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return RunOptions{Workdir: dir, Prompt: "x", LogFile: filepath.Join(dir, "run.log")}
}

func TestRunStream_ModelFromResultEvent(t *testing.T) {
	opts := fakeClaude(t, `{"type":"assistant","message":{"model":"claude-haiku-4-5-20251001","usage":{"output_tokens":50}}}
{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"output_tokens":20}}}
{"type":"result","result":"ok","total_cost_usd":0.3,"usage":{"input_tokens":5,"output_tokens":70},"modelUsage":{"claude-opus-5-5":{"outputTokens":20,"costUSD":0.29},"claude-haiku-4-5-20251001":{"outputTokens":50,"costUSD":0.01}}}
`)
	opts.MaxTokens = 1_000_000
	usage, err := claudeBackend{}.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if usage.Model != "claude-opus-5-5" {
		t.Fatalf("model = %q", usage.Model)
	}
}

func TestRunStream_ModelSurvivesAbort(t *testing.T) {
	opts := fakeClaude(t, `{"type":"assistant","message":{"model":"claude-opus-5-5","usage":{"input_tokens":600,"output_tokens":600}}}
`)
	opts.MaxTokens = 1000
	usage, err := claudeBackend{}.Run(context.Background(), opts)
	if !errors.Is(err, ErrTokenCapExceeded) {
		t.Fatalf("want ErrTokenCapExceeded, got %v", err)
	}
	if usage.Model != "claude-opus-5-5" {
		t.Fatalf("aborted run lost its model: %q", usage.Model)
	}
}

func TestCodexModel_PrefersTheRequestedModel(t *testing.T) {
	t.Setenv("CODEX_HOME", t.TempDir())
	if got := codexModel(RunOptions{Model: "gpt-5.6-luna"}); got != "gpt-5.6-luna" {
		t.Fatalf("got %q", got)
	}
	if got := RunnerLabel("OpenAI Codex", codexModel(RunOptions{Model: "gpt-5.5"})); got != "OpenAI Codex (GPT-5.5)" {
		t.Fatalf("label %q", got)
	}
}

func TestCodexModel_FallsBackToTheConfiguredModel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	config := "model = \"gpt-5.6-terra\"\nmodel_reasoning_effort = \"medium\"\n\n[profiles.fast]\nmodel = \"gpt-reserve\"\n"
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := codexModel(RunOptions{}); got != "gpt-5.6-terra" {
		t.Fatalf("got %q, want the top-level model, not a profile's", got)
	}
	if got := codexModel(RunOptions{NoTools: true}); got != "" {
		t.Fatalf("a no-tools run ignores the user config, so its model is unknown: got %q", got)
	}
}

func TestCodexConfigModel_IgnoresSectionsAndMissingKeys(t *testing.T) {
	if got := codexConfigModel("[profiles.x]\nmodel = \"gpt-reserve\"\n"); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := codexConfigModel(""); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestRunStream_CountsAMessageSplitAcrossEventsOnce(t *testing.T) {
	opts := fakeClaude(t, `{"type":"assistant","message":{"id":"msg_1","model":"claude-opus-5-5","content":[{"type":"thinking"}],"usage":{"input_tokens":2,"output_tokens":8,"cache_creation_input_tokens":400}}}
{"type":"assistant","message":{"id":"msg_1","model":"claude-opus-5-5","content":[{"type":"tool_use","name":"Read","input":{}}],"usage":{"input_tokens":2,"output_tokens":8,"cache_creation_input_tokens":400}}}
{"type":"assistant","message":{"id":"msg_2","model":"claude-opus-5-5","content":[{"type":"text"}],"usage":{"input_tokens":2,"output_tokens":5,"cache_creation_input_tokens":100}}}
`)
	opts.MaxTokens = 600
	usage, err := claudeBackend{}.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("a run of 517 tokens hit a 600 ceiling: %v", err)
	}
	if usage.TotalTokens != 517 {
		t.Fatalf("TotalTokens = %d, want 517", usage.TotalTokens)
	}
}

func TestRunStream_CacheReadsCostButDoNotCountTowardTheCeiling(t *testing.T) {
	opts := fakeClaude(t, `{"type":"assistant","message":{"id":"msg_1","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":10,"cache_read_input_tokens":5000000}}}
`)
	opts.MaxTokens = 1000
	usage, err := claudeBackend{}.Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("cache reads tripped the ceiling: %v", err)
	}
	if usage.TotalTokens != 20 {
		t.Fatalf("TotalTokens = %d, want 20", usage.TotalTokens)
	}
	if usage.CostUSD < 1 {
		t.Fatalf("CostUSD = %v, want the 5M cache reads priced in", usage.CostUSD)
	}
}

func TestRunStream_ResultTotalLeavesOutCacheReads(t *testing.T) {
	opts := fakeClaude(t, `{"type":"result","result":"ok","total_cost_usd":0.5,"usage":{"input_tokens":8,"output_tokens":748,"cache_creation_input_tokens":50369,"cache_read_input_tokens":149225}}
`)
	usage, err := claudeBackend{}.Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if usage.InputTokens != 50377 || usage.OutputTokens != 748 || usage.TotalTokens != 51125 {
		t.Fatalf("usage = %+v, want input 50377, output 748, total 51125", usage)
	}
	if usage.CostUSD != 0.5 {
		t.Fatalf("CostUSD = %v, want the CLI's own 0.5", usage.CostUSD)
	}
}
