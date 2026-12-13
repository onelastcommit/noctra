package pipeline

import (
	"testing"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/config"
)

func gatePipeline(t *testing.T, backend string, cfg *config.Config) *Pipeline {
	t.Helper()
	b, err := agent.New(backend)
	if err != nil {
		t.Fatal(err)
	}
	p := &Pipeline{cfg: cfg, agent: b}
	p.review = p.newReviewGate()
	return p
}

func TestNewReviewGate_GeminiWithoutAKeyIsOff(t *testing.T) {
	p := gatePipeline(t, "claude", &config.Config{ReviewBackend: "gemini", GeminiMode: "api"})
	if p.review.Enabled() {
		t.Fatal("Gemini API mode without a key must stay off")
	}
}

func TestNewReviewGate_UsesTheConfiguredAgent(t *testing.T) {
	p := gatePipeline(t, "claude", &config.Config{ReviewBackend: "codex", ReviewModel: "gpt-5.6-terra"})
	if !p.review.Enabled() {
		t.Fatal("REVIEW_BACKEND=codex should enable the gate")
	}
	if got := p.review.Label(); got != "OpenAI Codex `gpt-5.6-terra`" {
		t.Fatalf("Label() = %q", got)
	}
}

func TestNewReviewGate_ReviewModelDefaultsToTheBackendsModel(t *testing.T) {
	cfg := &config.Config{ReviewBackend: "claude", AgentModels: map[string]string{"claude": "claude-sonnet-5-5"}}
	if got := gatePipeline(t, "codex", cfg).review.Label(); got != "Claude Code `claude-sonnet-5-5`" {
		t.Fatalf("Label() = %q", got)
	}
}

func TestLessonsGate_FallsBackToTheMainBackendsLightModel(t *testing.T) {
	p := gatePipeline(t, "claude", &config.Config{ReviewBackend: "gemini", GeminiMode: "api"})
	g := p.lessonsGate()
	if !g.Enabled() {
		t.Fatal("lessons must not need Gemini")
	}
	if got := g.Label(); got != "Claude Code `haiku`" {
		t.Fatalf("Label() = %q, want the light model", got)
	}

	p = gatePipeline(t, "codex", &config.Config{ReviewBackend: "gemini", GeminiMode: "api", LightModels: map[string]string{"codex": "gpt-5.6-luna"}})
	if got := p.lessonsGate().Label(); got != "OpenAI Codex `gpt-5.6-luna`" {
		t.Fatalf("Label() = %q, want CODEX_LIGHT_MODEL", got)
	}
}

func TestLessonsGate_PrefersTheConfiguredReviewer(t *testing.T) {
	p := gatePipeline(t, "claude", &config.Config{ReviewBackend: "copilot"})
	if p.lessonsGate() != p.review {
		t.Fatal("a configured reviewer should also summarise lessons")
	}
}

func TestLessonsGate_OffForABackendWithoutAToolLessMode(t *testing.T) {
	p := gatePipeline(t, "antigravity", &config.Config{ReviewBackend: "gemini", GeminiMode: "api"})
	if p.lessonsGate().Enabled() {
		t.Fatal("antigravity cannot run tool-less, so lessons need a reviewer")
	}
}
