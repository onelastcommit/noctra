package pipeline

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/review"
)

const textRunTimeout = 10 * time.Minute

func (p *Pipeline) newReviewGate() *review.Gate {
	if !p.cfg.ReviewsWithAgent() {
		return review.NewWithMode(p.cfg.GeminiMode, p.cfg.GeminiAPIKey, p.cfg.GeminiModel).
			WithLanguage(agent.LanguageSection(p.cfg.EnglishVariant))
	}
	backend, err := agent.New(p.cfg.ReviewBackend)
	if err != nil || !agent.NoToolsSupported(backend.Name()) {
		slog.Warn("review gate off: REVIEW_BACKEND cannot run without tools", "backend", p.cfg.ReviewBackend, "err", err)
		return nil
	}
	model := p.cfg.ReviewModel
	if model == "" {
		model = p.cfg.ModelFor(backend.Name())
	}
	return review.NewAgent(backend.Label(), model, p.textRun(backend, model, "review"))
}

func (p *Pipeline) lessonsGate() *review.Gate {
	if p.review.Enabled() {
		return p.review
	}
	if !agent.NoToolsSupported(p.agent.Name()) {
		return nil
	}
	model := p.lightModel(p.agent)
	return review.NewAgent(p.agent.Label(), model, p.textRun(p.agent, model, "lessons"))
}

func (p *Pipeline) textRun(backend agent.Backend, model, source string) review.AgentRunner {
	return func(ctx context.Context, prompt string) (string, error) {
		dir, err := os.MkdirTemp("", "noctra-"+source+"-*")
		if err != nil {
			return "", err
		}
		defer func() { _ = os.RemoveAll(dir) }()

		logFile := filepath.Join(dir, "run.log")
		usage, runErr := p.runAgent(ctx, backend, agent.RunOptions{
			Workdir:   dir,
			Prompt:    prompt,
			LogFile:   logFile,
			Timeout:   textRunTimeout,
			MaxTokens: p.cfg.AgentMaxTokens,
			Model:     model,
			NoTools:   true,
		})
		p.chargeUsage(usage, source, "", "", backend)
		raw, _ := os.ReadFile(logFile)
		if runErr != nil {
			return "", errors.New(describeAgentFailure(backend, string(raw), runErr).detail)
		}
		return agent.LastResponse(string(raw)), nil
	}
}
