package authcheck

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/onelastcommit/noctra/internal/ghauth"
	"github.com/onelastcommit/noctra/internal/github"
)

const repoProbeConcurrency = 4

const maxNamedRepos = 3

const repoFix = "for a moved or deleted repository, point its Linear project's Repo: line at the new name and delete the old clone shown by `noctra repos list`; for a new owner, install noctra-agent there"

type repoProbe struct {
	ownerRepo string
	fullName  string
	err       error
}

func Repositories(lookup RepoLookup, repos func(ctx context.Context) []string) Check {
	return Check{Name: "Repositories", Run: func(ctx context.Context) Result {
		probes := probeRepos(ctx, lookup, repos(ctx))
		if ctx.Err() != nil {
			return Result{Skipped: true, Detail: "repository probe did not finish: " + ctx.Err().Error()}
		}
		if slices.ContainsFunc(probes, func(p repoProbe) bool { return ghauth.IsLinkRejected(p.err) }) {
			return Result{Skipped: true, Detail: "the GitHub App link is broken; see the GitHub App check"}
		}
		return summariseProbes(probes)
	}}
}

func probeRepos(ctx context.Context, lookup RepoLookup, list []string) []repoProbe {
	probes := make([]repoProbe, len(list))
	sem := make(chan struct{}, repoProbeConcurrency)
	var wg sync.WaitGroup
	for i, ownerRepo := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			fullName, err := lookup(ctx, ownerRepo)
			probes[i] = repoProbe{ownerRepo: ownerRepo, fullName: fullName, err: err}
		}()
	}
	wg.Wait()
	return probes
}

func summariseProbes(probes []repoProbe) Result {
	var lines, reasons []string
	fix := ""
	failed := 0
	reposByReason := map[string][]string{}
	for _, p := range probes {
		if p.healthy() {
			continue
		}
		failed++
		if problem := p.repoProblem(); problem != "" {
			lines = append(lines, problem)
			fix = repoFix
			continue
		}
		reason := p.sharedReason()
		if _, seen := reposByReason[reason]; !seen {
			reasons = append(reasons, reason)
		}
		reposByReason[reason] = append(reposByReason[reason], p.ownerRepo)
	}
	if failed == 0 {
		return Result{OK: true}
	}
	for _, reason := range reasons {
		lines = append(lines, nameRepos(reposByReason[reason])+": "+reason)
	}
	return Result{
		Detail: fmt.Sprintf("%d of %d cloned repositories need attention:\n  - %s", failed, len(probes), strings.Join(lines, "\n  - ")),
		Fix:    fix,
	}
}

func (p repoProbe) healthy() bool {
	return p.err == nil && strings.EqualFold(p.fullName, p.ownerRepo)
}

func (p repoProbe) repoProblem() string {
	switch {
	case p.err == nil:
		return p.ownerRepo + " moved to " + p.fullName
	case errors.Is(p.err, github.ErrAppNotInstalled):
		return p.ownerRepo + ": noctra-agent is not installed on it (moved, deleted, or never installed)"
	case errors.Is(p.err, github.ErrRepoNotFound):
		return p.ownerRepo + ": not found (deleted, or no access)"
	default:
		return ""
	}
}

func (p repoProbe) sharedReason() string {
	var se *ghauth.ServiceError
	if errors.As(p.err, &se) {
		return strings.ReplaceAll(se.Error(), p.ownerRepo, "<repo>")
	}
	return strings.ReplaceAll(firstLine(p.err.Error(), nil), p.ownerRepo, "<repo>")
}

func nameRepos(repos []string) string {
	if len(repos) <= maxNamedRepos {
		return strings.Join(repos, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(repos[:maxNamedRepos], ", "), len(repos)-maxNamedRepos)
}
