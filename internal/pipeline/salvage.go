package pipeline

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/github"
	"github.com/onelastcommit/noctra/internal/repo"
	"github.com/onelastcommit/noctra/internal/source"
)

type ticketSalvage struct {
	issue    source.Ticket
	resolved repo.Resolved
	worktree repo.Worktree
	backend  agent.Backend
	usage    agent.Usage
	reason   string
	logger   *slog.Logger
}

func (p *Pipeline) salvageTicketWork(ctx context.Context, s ticketSalvage) string {
	main := "origin/" + s.resolved.MainBranch
	dirty, err := workingTreeChanged(ctx, s.worktree.Path)
	if err != nil {
		s.logger.Warn("could not check worktree for salvageable work", "err", err)
		return ""
	}
	if dirty && !p.commitSalvagedWork(ctx, s) {
		return ""
	}
	ahead, err := branchAhead(ctx, s.worktree.Path, main)
	if err != nil || !ahead {
		s.logger.Info("aborted run left no work to salvage")
		return ""
	}
	if err := runIn(ctx, s.worktree.Path, "git", "push", "-u", "origin", s.worktree.Branch); err != nil {
		s.logger.Warn("could not push salvaged work", "err", err)
		return ""
	}
	if existing, _ := ghOpenPRForBranch(ctx, s.resolved.Path, s.worktree.Branch); existing != "" {
		s.logger.Info("salvaged work pushed to the existing PR", "url", existing)
		return existing
	}
	prURL, err := ghCreateDraftPR(ctx, s.resolved.Path,
		salvagedTicketPRTitle(s.issue),
		salvagedTicketPRBody(s.issue, s.reason, gitDiffStat(ctx, s.worktree.Path, main), agent.RunnerLabel(s.backend.Label(), s.usage.Model)),
		s.resolved.MainBranch, s.worktree.Branch)
	if err != nil {
		s.logger.Warn("could not open draft PR for salvaged work", "err", err)
		return ""
	}
	s.logger.Info("salvaged aborted ticket work into a draft PR", "url", prURL)
	return prURL
}

func (p *Pipeline) commitSalvagedWork(ctx context.Context, s ticketSalvage) bool {
	if err := runIn(ctx, s.worktree.Path, "git", "add", "-A"); err != nil {
		s.logger.Warn("could not stage salvaged work", "err", err)
		return false
	}
	staged, err := hasStagedChanges(ctx, s.worktree.Path)
	if err != nil {
		s.logger.Warn("could not inspect staged salvaged work", "err", err)
		return false
	}
	if !staged {
		return true
	}
	subject := salvagedTicketPRTitle(s.issue)
	if repo.UsesConventionalCommits(s.resolved.Path) {
		subject = conventionalSubject("chore", false, s.issue.Title+" (partial)", s.issue.Identifier)
	}
	msg := appendCoAuthorTrailer(
		fmt.Sprintf("%s\n\nPartial work by Noctra using %s, saved when the run %s.\n\nTicket: %s",
			subject, agent.RunnerLabel(s.backend.Label(), s.usage.Model), s.reason, s.issue.URL),
		s.backend.CoAuthor())
	if err := runIn(ctx, s.worktree.Path, "git", "commit", "--no-verify", "-m", msg); err != nil {
		s.logger.Warn("could not commit salvaged work", "err", err)
		return false
	}
	return true
}

func salvagedTicketPRTitle(issue source.Ticket) string {
	return fmt.Sprintf("%s: %s (partial)", issue.Identifier, issue.Title)
}

func salvagedTicketPRBody(issue source.Ticket, reason, diffStat, runner string) string {
	if diffStat == "" {
		diffStat = "(diffstat unavailable)"
	}
	return fmt.Sprintf(`## 🛑 Partial work: %s

**The run %s, so this diff is UNVERIFIED.** It is a draft so the work is not thrown away: the next attempt on the ticket carries on from this branch, and the PR becomes ready for review when a run finishes.

**Ticket:** %s

## Changes on the branch

`+"```"+`
%s
`+"```"+`

---

*Saved by [Noctra](https://github.com/onelastcommit/noctra) 🦉 using %s*
%s`, issue.Title, reason, issue.URL, diffStat, runner, github.NoctraPRBodyMarker)
}

func salvageNote(prURL string) string {
	if prURL == "" {
		return ""
	}
	return fmt.Sprintf("\n\nThe work so far is saved as a draft PR: %s. The next attempt carries on from it.", prURL)
}

func ghPublishPR(ctx context.Context, repoPath, title, body, base, head string) (string, error) {
	existing, _ := ghOpenPRForBranch(ctx, repoPath, head)
	if existing == "" {
		return ghCreatePR(ctx, repoPath, title, body, base, head)
	}
	for _, args := range [][]string{
		{"pr", "edit", existing, "--title", title, "--body", body},
		{"pr", "ready", existing},
	} {
		cmd, err := github.CommandInDir(ctx, repoPath, args...)
		if err != nil {
			return "", err
		}
		if out, err := cmd.CombinedOutput(); err != nil && !strings.Contains(string(out), "is already") {
			return "", fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	return existing, nil
}
