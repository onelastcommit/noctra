package review

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func agentReturning(text string, err error) AgentRunner {
	return func(context.Context, string) (string, error) { return text, err }
}

func TestAgentGate_ReadsAFencedStructuredReview(t *testing.T) {
	g := NewAgent("Claude Code", "claude-sonnet-5-5", agentReturning("```json\n{\"verdict\":\"FAIL\",\"summary\":\"Missing a nil check.\",\"findings\":[{\"path\":\"a.go\",\"line\":3,\"severity\":\"high\",\"comment\":\"Check err.\"}]}\n```", nil))
	r, err := g.Review(context.Background(), "title", "desc", "diff")
	if err != nil {
		t.Fatal(err)
	}
	if r.Passed || r.Skipped || r.Summary != "Missing a nil check." || len(r.Findings) != 1 || r.Findings[0].Line != 3 {
		t.Fatalf("result = %+v", r)
	}
}

func TestAgentGate_FallsBackToTheVerdictLine(t *testing.T) {
	g := NewAgent("OpenAI Codex", "", agentReturning("VERDICT: PASS\nLooks good.", nil))
	r, err := g.Review(context.Background(), "t", "d", "diff")
	if err != nil || !r.Passed || r.Skipped {
		t.Fatalf("result = %+v, err = %v", r, err)
	}
}

func TestAgentGate_AFailedRunSkipsTheGate(t *testing.T) {
	g := NewAgent("GitHub Copilot", "", agentReturning("", errors.New("not authenticated")))
	r, err := g.Review(context.Background(), "t", "d", "diff")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
	if !r.Skipped || !r.Passed || !strings.Contains(r.Body, "not authenticated") {
		t.Fatalf("result = %+v", r)
	}
}

func TestAgentGate_EmptyAnswerSkipsTheGate(t *testing.T) {
	g := NewAgent("Claude Code", "", agentReturning("  ", nil))
	if _, err := g.Review(context.Background(), "t", "d", "diff"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}

func TestAgentGate_SummarizesLessons(t *testing.T) {
	var prompt string
	g := NewAgent("Claude Code", "haiku", func(_ context.Context, p string) (string, error) {
		prompt = p
		return "\n- Prefer table tests.\n", nil
	})
	got, err := g.SummarizeLessons(context.Background(), "- old", "diff --git a b")
	if err != nil || got != "- Prefer table tests." {
		t.Fatalf("got %q, err %v", got, err)
	}
	if !strings.Contains(prompt, "- old") || !strings.Contains(prompt, "diff --git a b") {
		t.Fatalf("prompt lost its inputs:\n%s", prompt)
	}
}

func TestGateLabel(t *testing.T) {
	cases := map[string]*Gate{
		"Gemini `gemini-2.5-pro` via `api`": New("key", "gemini-2.5-pro"),
		"Claude Code `haiku`":               NewAgent("Claude Code", "haiku", agentReturning("", nil)),
		"OpenAI Codex":                      NewAgent("OpenAI Codex", "", agentReturning("", nil)),
	}
	for want, g := range cases {
		if got := g.Label(); got != want {
			t.Errorf("Label() = %q, want %q", got, want)
		}
	}
	if NewAgent("Claude Code", "", nil).Enabled() {
		t.Error("an agent gate without a runner must be disabled")
	}
}
