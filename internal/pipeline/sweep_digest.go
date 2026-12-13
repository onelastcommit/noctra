package pipeline

import (
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/budget"
	"github.com/onelastcommit/noctra/internal/notify"
	"github.com/onelastcommit/noctra/internal/sweep"
)

type sweepOutcomeKind int

const (
	sweepOpenedPR sweepOutcomeKind = iota
	sweepAborted
	sweepFailed
	sweepNothingToDo
)

type sweepOutcome struct {
	job    sweep.Job
	kind   sweepOutcomeKind
	icon   string
	status string
	detail string
	prURL  string
	usage  agent.Usage
}

type sweepDigest struct {
	mu       sync.Mutex
	outcomes []sweepOutcome
}

func (d *sweepDigest) add(o sweepOutcome) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.outcomes = append(d.outcomes, o)
}

func (d *sweepDigest) message() string {
	d.mu.Lock()
	outcomes := slices.Clone(d.outcomes)
	d.mu.Unlock()
	if len(outcomes) == 0 {
		return ""
	}
	slices.SortStableFunc(outcomes, func(a, b sweepOutcome) int { return int(a.kind) - int(b.kind) })

	var (
		lines  []string
		quiet  []string
		prs    int
		tokens int64
		cost   float64
	)
	for _, o := range outcomes {
		tokens += o.usage.TotalTokens
		cost += o.usage.CostUSD
		target := fmt.Sprintf("%s on %s", notify.EscapeMarkdown(o.job.Task.Name), notify.EscapeMarkdown(o.job.RepoSlug))
		switch o.kind {
		case sweepOpenedPR:
			prs++
			lines = append(lines, fmt.Sprintf("%s %s: %s", o.icon, target, o.prURL))
		case sweepNothingToDo:
			quiet = append(quiet, target)
		default:
			line := fmt.Sprintf("%s %s: %s", o.icon, target, o.status)
			if o.detail != "" {
				line += "\n" + notify.EscapeMarkdown(truncateDetail(o.detail))
			}
			if o.prURL != "" {
				line += "\nDraft PR: " + o.prURL
			}
			lines = append(lines, line)
		}
	}
	if len(quiet) > 0 {
		lines = append(lines, "🔕 Nothing to change: "+strings.Join(quiet, ", "))
	}

	header := fmt.Sprintf("🧹 *Sweep finished*: %s, %s", plural(len(outcomes), "task"), plural(prs, "PR"))
	msg := header + "\n\n" + strings.Join(lines, "\n")
	if tokens > 0 {
		msg += fmt.Sprintf("\n\n%s tokens", budget.FormatTokens(tokens))
		if cost > 0 {
			msg += fmt.Sprintf(" · ~$%.2f", cost)
		}
	}
	return msg
}

func plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
