package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/github"
	"github.com/onelastcommit/noctra/internal/lessons"
	"github.com/onelastcommit/noctra/internal/notify"
	"github.com/onelastcommit/noctra/internal/repo"
	"github.com/onelastcommit/noctra/internal/state"
	"github.com/onelastcommit/noctra/internal/sweep"
	"github.com/onelastcommit/noctra/internal/watch"
)

func (p *Pipeline) runWatcher(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()

	slog.Info("pr watcher starting",
		"interval", p.cfg.PRPollInterval,
		"max_iterations", p.cfg.MaxPRIterations,
		"trusted_reviewers", p.cfg.TrustedReviewers,
	)

	ticker := time.NewTicker(p.cfg.PRPollInterval)
	defer ticker.Stop()

	select {
	case <-ctx.Done():
		return
	case <-time.After(5 * time.Second):
	}
	p.prPollOnce(ctx, wg)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.prPollOnce(ctx, wg)
		}
	}
}

func (p *Pipeline) prPollOnce(ctx context.Context, wg *sync.WaitGroup) {
	lessons.ProcessMergedPRs(ctx, p.store, p.gh, p.resolver, p.review)

	scanCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	changes, err := p.watcher.Scan(scanCtx)
	cancel()
	if err != nil {
		slog.Warn("pr poll: scan failed", "err", err)
		return
	}

	slog.Info("pr poll", "prs_with_changes", len(changes))

	for _, ch := range changes {
		identifier := identifierFromBranch(ch.PR.HeadRefName, ch.PR.URL)
		newComments, newReviews := countEvents(ch.Events)
		ciFailed := ch.CIFailure != nil

		if len(ch.Events) == 0 && !ciFailed {
			reason := "none"
			if len(ch.Skipped) > 0 {
				reason = "untrusted-bot"
			}
			slog.Info("pr poll detail",
				"pr", ch.PR.Number, "id", identifier,
				"new_comments", newComments, "new_reviews", newReviews,
				"ci_failed", ciFailed,
				"action", "skip", "reason", reason,
			)
			p.advanceCursor(ch)
			continue
		}

		if identifier == "" {
			slog.Warn("pr poll: branch is not a Noctra branch; skipping",
				"branch", ch.PR.HeadRefName)
			continue
		}

		cursor := p.store.Get(ch.PR.URL)
		if cursor.Iterations >= p.cfg.MaxPRIterations {
			slog.Info("pr poll detail",
				"pr", ch.PR.Number, "id", identifier,
				"new_comments", newComments, "new_reviews", newReviews,
				"ci_failed", ciFailed,
				"action", "skip", "reason", "cap",
			)
			p.advanceCursor(ch)
			continue
		}

		p.mu.Lock()
		if _, dupe := p.active[identifier]; dupe {
			p.mu.Unlock()
			slog.Info("pr poll detail",
				"pr", ch.PR.Number, "id", identifier,
				"new_comments", newComments, "new_reviews", newReviews,
				"ci_failed", ciFailed,
				"action", "skip", "reason", "in-progress",
			)
			continue
		}
		if len(p.active) >= p.cfg.MaxConcurrent {
			p.mu.Unlock()
			slog.Info("pr poll detail",
				"pr", ch.PR.Number, "id", identifier,
				"new_comments", newComments, "new_reviews", newReviews,
				"ci_failed", ciFailed,
				"action", "skip", "reason", "at-capacity",
			)
			continue
		}
		ticketCtx, ticketCancel := context.WithCancel(ctx)
		p.active[identifier] = struct{}{}
		p.activeMeta[identifier] = activeRunMeta{runType: "iterate", startedAt: time.Now()}
		p.cancels[identifier] = ticketCancel
		p.mu.Unlock()
		p.publishDashboardChange()

		slog.Info("pr poll detail",
			"pr", ch.PR.Number, "id", identifier,
			"new_comments", newComments, "new_reviews", newReviews,
			"ci_failed", ciFailed,
			"action", "iterate",
		)

		wg.Add(1)
		go func(ch watch.PRChanges, id string) {
			defer wg.Done()
			defer p.markDone(id)
			p.iteratePR(ticketCtx, ch, id)
		}(ch, identifier)
	}
}

func feedbackItems(ch watch.PRChanges) []agent.FeedbackItem {
	items := make([]agent.FeedbackItem, 0, len(ch.Events))
	for _, ev := range ch.Events {
		item := agent.FeedbackItem{
			Kind:   string(ev.Type),
			Author: ev.Author.Login,
			Human:  !ev.Author.IsBot(),
			Body:   ev.Body,
			URL:    ev.URL,
			State:  ev.ReviewState,
			Path:   ev.Path,
			Line:   ev.Line,
		}
		if ev.ReplyTo != nil {
			item.ReplyToAuthor = ev.ReplyTo.Author.Login
			item.ReplyToBody = ev.ReplyTo.Body
		}
		items = append(items, item)
	}
	return items
}

const triageTimeout = 3 * time.Minute

func (p *Pipeline) shouldTriage(ch watch.PRChanges, backend agent.Backend) bool {
	return p.cfg.PRTriage && agent.TriageSupported(backend.Name()) && ch.CIFailure == nil && len(ch.Events) > 0
}

func (p *Pipeline) triageFeedback(ctx context.Context, ch watch.PRChanges, identifier string, backend agent.Backend, items []agent.FeedbackItem) (agent.TriageVerdict, bool) {
	logger := slog.With("id", identifier, "pr", ch.PR.URL)
	dir, err := os.MkdirTemp("", "noctra-triage-*")
	if err != nil {
		logger.Warn("triage: no scratch dir; engaging without it", "err", err)
		return agent.TriageVerdict{}, false
	}
	defer func() { _ = os.RemoveAll(dir) }()

	logFile := filepath.Join(p.cfg.LogDir, identifier+".log")
	_ = agent.AttemptHeader(logFile)
	offset := agent.OffsetBefore(logFile)

	usage, runErr := p.runAgent(ctx, backend, agent.RunOptions{
		Workdir:   dir,
		Prompt:    agent.BuildTriagePrompt(agent.TriageInput{PRNumber: ch.PR.Number, PRTitle: ch.PR.Title, Feedback: items}),
		LogFile:   logFile,
		Timeout:   triageTimeout,
		MaxTokens: p.cfg.AgentMaxTokens,
		Model:     agent.TriageModel(backend.Name()),
		NoTools:   true,
	})
	p.chargeUsage(usage, "triage", identifier, ch.PR.URL, backend)
	if runErr != nil {
		logger.Warn("triage failed; engaging anyway", "err", runErr)
		return agent.TriageVerdict{}, false
	}
	verdict, ok := agent.ExtractTriage(agent.ReadAfter(logFile, offset))
	if !ok {
		logger.Warn("triage gave no readable verdict; engaging anyway")
	}
	return verdict, ok
}

func countEvents(events []watch.Event) (comments, reviews int) {
	for _, ev := range events {
		switch ev.Type {
		case watch.EventComment:
			comments++
		case watch.EventReview:
			reviews++
		}
	}
	return
}

func (p *Pipeline) resolveIterateBackend(ctx context.Context, prURL, identifier string) agent.Backend {
	if p.store != nil {
		if cursor := p.store.Get(prURL); cursor.AgentBackend != "" {
			if b, err := agent.New(cursor.AgentBackend); err == nil {
				return b
			}
			slog.Warn("persisted backend invalid — trying labels",
				"id", identifier, "backend", cursor.AgentBackend)
		}
	}

	if issue, err := p.linear.GetIssueByIdentifier(ctx, identifier); err == nil {
		if label := issue.BackendLabel(); label != "" {
			if b, err := agent.New(label); err == nil {
				return b
			}
		}
	}

	return p.agent
}

func (p *Pipeline) iteratePR(ctx context.Context, ch watch.PRChanges, identifier string) {
	startedAt := time.Now()
	logger := slog.With("id", identifier, "pr", ch.PR.URL)
	logger.Info("re-engaging on PR", "events", len(ch.Events), "ci_failed", ch.CIFailure != nil)

	backend := p.resolveIterateBackend(ctx, ch.PR.URL, identifier)
	items := feedbackItems(ch)

	if p.shouldTriage(ch, backend) {
		if verdict, ok := p.triageFeedback(ctx, ch, identifier, backend, items); ok && !verdict.Act {
			logger.Info("triage: nothing needs a response; not engaging", "reason", verdict.Reason)
			p.advanceCursor(ch)
			return
		}
	}

	p.ackEngagement(ctx, ch)
	run := state.RunHistory{
		Identifier: identifier, TicketID: identifier, PRURL: ch.PR.URL,
		AgentBackend: backend.Name(), RunType: "iterate", StartedAt: startedAt,
	}

	p.notifier.Send(ctx, fmt.Sprintf("🔄 *%s* — %s on PR #%d", notify.EscapeMarkdown(displayName(identifier)), engagementSummary(ch), ch.PR.Number))

	ref := ch.PR.RepoURL
	if ref == "" {
		var err error
		ref, err = prRepoOwnerRepo(ch.PR.URL)
		if err != nil {
			logger.Error("could not parse PR repo from URL", "err", err)
			p.recordIteration(ctx, ch, identifier, ch.PR.Number, "")
			p.finishRun(run, "failed")
			return
		}
	}
	resolved, err := p.resolver.ResolveDirect(ctx, ref, "")
	if err != nil {
		logger.Error("repo resolve (direct) failed", "err", err, "ref", ref)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, "")
		p.finishRun(run, "failed")
		return
	}
	run.Repo = filepath.Base(resolved.Path)

	p.mu.Lock()
	p.activeRepos[identifier] = filepath.Base(resolved.Path)
	p.mu.Unlock()
	p.publishDashboardChange()

	wt, err := repo.ResumeWorktreeWithBranch(ctx, p.cfg.WorktreeBase, identifier, resolved.Path, ch.PR.HeadRefName)
	if err != nil {
		logger.Error("resume worktree failed", "err", err)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, "")
		p.finishRun(run, "failed")
		return
	}
	logger.Info("resume worktree", "path", wt.Path)
	defer repo.CleanupWorktree(ctx, resolved.Path, p.cfg.WorktreeBase, identifier)

	var title, description, issueID string
	if issue, err := p.linear.GetIssueByIdentifier(ctx, identifier); err == nil {
		title = issue.Title
		description = issue.Description
		issueID = issue.ID
	} else {
		logger.Warn("could not fetch Linear ticket — proceeding without context", "err", err)
		title = identifier
	}

	var ciItems []agent.CIItem
	if ch.CIFailure != nil {
		for _, chk := range ch.CIFailure.FailedChecks {
			item := agent.CIItem{Name: chk.CheckName(), URL: chk.URL()}
			if logs, err := p.gh.CheckLogs(ctx, chk); err == nil {
				item.Logs = logs
			} else if errors.Is(err, github.ErrNotActionsRun) {
				logger.Debug("skipping log fetch for non-Actions check", "check", chk.CheckName())
			} else {
				logger.Warn("could not fetch CI logs; the agent will reproduce the failure locally", "check", chk.CheckName(), "err", err)
			}
			ciItems = append(ciItems, item)
		}
	}

	repoLessons := p.repoLessons(repo.Slug(filepath.Base(resolved.Path)))

	var priorReasoning string
	if p.store != nil {
		priorReasoning = p.store.Get(ch.PR.URL).LastReasoning
	}

	prompt := agent.BuildFixPrompt(agent.FixPromptInput{
		Identifier:     identifier,
		Title:          title,
		Description:    description,
		PRNumber:       ch.PR.Number,
		PRURL:          ch.PR.URL,
		Feedback:       items,
		CI:             ciItems,
		RepoLessons:    repoLessons,
		PriorReasoning: priorReasoning,
	})

	logFile := filepath.Join(p.cfg.LogDir, identifier+".log")
	_ = agent.AttemptHeader(logFile)
	offset := agent.OffsetBefore(logFile)

	logger.Info("running agent", "backend", backend.Name(), "log", logFile)

	headBefore := gitHead(ctx, wt.Path)

	usage, runErr := p.runAgent(ctx, backend, agent.RunOptions{
		Workdir:       wt.Path,
		Env:           p.agentEnv(ctx, wt.Path),
		Prompt:        prompt,
		LogFile:       logFile,
		Timeout:       p.cfg.AgentTimeout,
		UseAgentTeams: p.cfg.UseAgentTeams,
		MaxTokens:     p.cfg.AgentMaxTokens,
	})

	if p.isKilled(identifier) {
		logger.Info("run killed by user")
		return
	}

	if ctx.Err() != nil {
		logger.Info("iteration cancelled (shutdown)", "reason", ctx.Err())
		return
	}

	if errors.Is(runErr, agent.ErrTimedOut) {
		p.chargeUsage(usage, "iterate", identifier, ch.PR.URL, backend)
		logger.Warn("iteration timed out — will retry next poll", "timeout", p.cfg.AgentTimeout)
		return
	}

	if errors.Is(runErr, agent.ErrTokenCapExceeded) {
		p.chargeUsage(usage, "iterate", identifier, ch.PR.URL, backend)
		logger.Warn("iteration aborted: per-run token ceiling reached",
			"max_tokens", p.cfg.AgentMaxTokens, "tokens", usage.TotalTokens)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "failed")
		return
	}

	output := agent.ReadAfter(logFile, offset)

	p.chargeUsage(usage, "iterate", identifier, ch.PR.URL, backend)
	p.pauseIfBudgetExceeded(ctx)

	if rateLimited(backend, runErr, output) {
		logger.Warn("rate limit detected during iteration")
		p.flagRateLimit()
		return
	}
	if runErr != nil {
		failure := describeAgentFailure(backend, output, runErr)
		logger.Error("agent run failed", "err", runErr, "detail", failure.detail, "auth", failure.auth)
		p.notifier.Send(ctx, fmt.Sprintf("%s *%s* — follow-up on PR #%d failed\n%s",
			failure.icon(), notify.EscapeMarkdown(displayName(identifier)), ch.PR.Number, notify.EscapeMarkdown(failure.detail)))
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "failed")
		return
	}

	if blocked := agent.BlockedLine(output); blocked != "" {
		logger.Info("blocked", "reason", blocked)
		if issueID != "" {
			_ = p.linear.Comment(ctx, issueID, fmt.Sprintf(
				"🚧 **Noctra: blocked on PR feedback**\n\n> %s\n\nLeft the PR as-is. Reply to the PR with clarification, then move the ticket to **%s** to retry.",
				blocked, p.cfg.TriggerState))
		}
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "blocked")
		return
	}

	summary := strings.TrimSpace(agent.ExtractSummary(output))

	if err := runIn(ctx, wt.Path, "git", "add", "-A"); err != nil {
		logger.Error("git add failed", "err", err)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "failed")
		return
	}
	staged, err := hasStagedChanges(ctx, wt.Path)
	if err != nil {
		logger.Error("git diff --cached failed", "err", err)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "failed")
		return
	}
	if staged {
		commitMsg := appendCoAuthorTrailer(
			fmt.Sprintf("fix: address PR feedback on %s\n\nFollow-up commit by Noctra using %s (%s).",
				identifier, agent.RunnerLabel(backend.Label(), usage.Model), engagementSummary(ch)),
			backend.CoAuthor())
		if err := runIn(ctx, wt.Path, "git", "commit", "-m", commitMsg); err != nil {
			logger.Error("git commit failed", "err", err)
			p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
			p.finishRun(run, "failed")
			return
		}
	}
	ahead, err := branchAhead(ctx, wt.Path, "origin/"+wt.Branch)
	if err != nil {
		logger.Error("git rev-list failed", "err", err)
		p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
		p.finishRun(run, "failed")
		return
	}
	headAfter := gitHead(ctx, wt.Path)
	moved := headBefore != "" && headAfter != headBefore
	if moved || ahead {
		if ahead {
			if err := runIn(ctx, wt.Path, "git", "push", "origin", wt.Branch); err != nil {
				logger.Error("git push failed", "err", err)
				p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
				p.finishRun(run, "failed")
				return
			}
		}
		sha := gitHeadShort(ctx, wt.Path)
		logger.Info("follow-up commit", "sha", sha, "branch", wt.Branch, "pushed_by_agent", !ahead)

		fullSHA := headAfter
		if p.store != nil && (fullSHA != "" || summary != "") {
			if err := p.store.Update(ch.PR.URL, func(r *state.PRState) {
				if fullSHA != "" {
					r.LastPushedSHA = fullSHA
				}
				r.LastReasoning = summary
			}); err != nil {
				logger.Warn("could not persist PR state", "err", err)
			}
		}

		convReply := fmt.Sprintf("Addressed in %s.", sha)
		if summary != "" {
			convReply = fmt.Sprintf("Addressed in %s.\n\n%s", sha, summary)
		}
		p.postIterationReplies(ctx, ch, output, sha, convReply, logger)

		p.notifier.Send(ctx, fmt.Sprintf("✅ *%s* — pushed follow-up to PR #%d (%s)",
			notify.EscapeMarkdown(displayName(identifier)), ch.PR.Number, engagementSummary(ch)))
	} else if nothingToRespondTo(ch, output) {
		logger.Info("no diff produced; agent judged nothing needed a response")
		p.finishRun(run, "no_change")
		p.advanceCursor(ch)
		return
	} else {
		logger.Info("no diff produced")
		convReply := "Noctra reviewed this but made no change — it appears already addressed or no longer applicable. Re-open if you'd like it revisited."
		if summary != "" {
			convReply = "Noctra reviewed this and made no code change:\n\n" + summary
		}
		p.postIterationReplies(ctx, ch, output, "", convReply, logger)
		if p.store != nil && summary != "" {
			if err := p.store.Update(ch.PR.URL, func(r *state.PRState) {
				r.LastReasoning = summary
			}); err != nil {
				logger.Warn("could not persist PR reasoning", "err", err)
			}
		}
		p.notifier.Send(ctx, fmt.Sprintf("✅ *%s* — reviewed PR #%d, no code changes needed",
			notify.EscapeMarkdown(displayName(identifier)), ch.PR.Number))
	}

	iterateStatus := "no_change"
	if moved || ahead {
		iterateStatus = "pr_opened"
	}
	run.Iterations = 1
	p.finishRun(run, iterateStatus)
	p.recordIteration(ctx, ch, identifier, ch.PR.Number, issueID)
}

func (p *Pipeline) recordIteration(ctx context.Context, ch watch.PRChanges, identifier string, prNumber int, issueID string) {
	var (
		iterations    int
		lastComment   time.Time
		lastReview    time.Time
		lastCISHA     string
		lastReasoning string
	)
	if err := p.store.Update(ch.PR.URL, func(r *state.PRState) {
		if r.TicketID == "" {
			r.TicketID = identifier
		}
		if ch.NewestComment.After(r.LastCommentAt) {
			r.LastCommentAt = ch.NewestComment
		}
		if ch.NewestReview.After(r.LastReviewAt) {
			r.LastReviewAt = ch.NewestReview
		}
		if ch.CIFailure != nil && ch.CIFailure.SHA != "" {
			r.LastCISHA = ch.CIFailure.SHA
			if len(ch.CIFailure.FailedChecks) > 0 {
				r.LastCIRunURL = ch.CIFailure.FailedChecks[0].URL()
			}
		}
		r.Iterations++
		r.LastIteratedAt = time.Now()
		iterations = r.Iterations
		lastComment = r.LastCommentAt
		lastReview = r.LastReviewAt
		lastCISHA = r.LastCISHA
		lastReasoning = r.LastReasoning
	}); err != nil {
		slog.Warn("pipeline: state update failed", "url", ch.PR.URL, "err", err)
		return
	}

	slog.Info("cursor advanced",
		"id", identifier, "pr", prNumber,
		"last_comment", lastComment, "last_review", lastReview,
		"last_ci_sha", lastCISHA,
		"iterations", fmt.Sprintf("%d/%d", iterations, p.cfg.MaxPRIterations),
	)

	if iterations >= p.cfg.MaxPRIterations {
		reason := capReason(lastReasoning, iterationCIRunURL(ch))
		msg := fmt.Sprintf("🛑 *%s* — PR #%d hit iteration cap (%d attempts). Needs human attention.",
			notify.EscapeMarkdown(displayName(identifier)), prNumber, iterations)
		if reason != "" {
			msg += "\n" + notify.EscapeMarkdown(reason)
		}
		p.notifier.Send(ctx, msg)
		if issueID != "" {
			comment := fmt.Sprintf(
				"🛑 **Noctra: PR iteration cap reached** (%d attempts on PR %s).\n\nNeeds a human to take a look — Noctra won't re-engage on this PR again unless you reset the iteration count in the state DB or close the PR.",
				iterations, ch.PR.URL)
			if reason != "" {
				comment += "\n\n**Last attempt:** " + reason
			}
			_ = p.linear.Comment(ctx, issueID, comment)
		}
	}
}

func (p *Pipeline) advanceCursor(ch watch.PRChanges) {
	if err := p.store.Update(ch.PR.URL, func(r *state.PRState) {
		if ch.NewestComment.After(r.LastCommentAt) {
			r.LastCommentAt = ch.NewestComment
		}
		if ch.NewestReview.After(r.LastReviewAt) {
			r.LastReviewAt = ch.NewestReview
		}
		if ch.CIFailure != nil && ch.CIFailure.SHA != "" {
			r.LastCISHA = ch.CIFailure.SHA
		}
	}); err != nil {
		slog.Warn("pipeline: cursor advance failed", "url", ch.PR.URL, "err", err)
	}
}

func (p *Pipeline) ackEngagement(ctx context.Context, ch watch.PRChanges) {
	for _, ev := range ch.Events {
		if ev.Type != watch.EventComment || ev.CommentID == "" {
			continue
		}
		if err := p.gh.AddEyesReaction(ctx, ch.PR.URL, ev.CommentID, ev.Path != ""); err != nil {
			slog.Warn("ack reaction failed", "pr", ch.PR.URL, "err", err)
		}
	}
}

func silentFindings(agentOutput string) map[int]bool {
	silent := map[int]bool{}
	findings, ok := agent.ExtractFindingReplies(agentOutput)
	if !ok {
		return silent
	}
	for _, f := range findings {
		if f.Silent() {
			silent[f.Finding-1] = true
		}
	}
	return silent
}

func respondableEvents(ch watch.PRChanges, agentOutput string) watch.PRChanges {
	silent := silentFindings(agentOutput)
	if len(silent) == 0 {
		return ch
	}
	out := ch
	out.Events = nil
	for i, ev := range ch.Events {
		if !silent[i] {
			out.Events = append(out.Events, ev)
		}
	}
	return out
}

func nothingToRespondTo(ch watch.PRChanges, agentOutput string) bool {
	return ch.CIFailure == nil && len(ch.Events) > 0 && len(respondableEvents(ch, agentOutput).Events) == 0
}

func (p *Pipeline) postIterationReplies(ctx context.Context, ch watch.PRChanges, agentOutput, sha, convReply string, logger *slog.Logger) {
	threadReplies := threadRepliesFor(ch, agentOutput, sha)

	p.gh.ReplyToThreadsByComment(ctx, ch.PR.URL, threadReplies)

	respondable := respondableEvents(ch, agentOutput)
	if hasConversationComment(respondable) {
		p.replyToConversation(ctx, respondable, convReply, logger)
		return
	}
	if shouldPostFallbackComment(respondable, len(threadReplies)) {
		if err := p.gh.PostComment(ctx, ch.PR.URL, convReply); err != nil {
			logger.Warn("post iteration reply failed", "err", err)
		}
	}
}

func threadRepliesFor(ch watch.PRChanges, agentOutput, sha string) map[int64]github.ThreadReply {
	threadReplies := map[int64]github.ThreadReply{}
	findings, ok := agent.ExtractFindingReplies(agentOutput)
	if !ok {
		return threadReplies
	}
	for _, f := range findings {
		idx := f.Finding - 1
		if f.Silent() || idx < 0 || idx >= len(ch.Events) {
			continue
		}
		ev := ch.Events[idx]
		if ev.Path == "" || ev.ThreadID == "" {
			continue
		}
		threadID, err := strconv.ParseInt(ev.ThreadID, 10, 64)
		if err != nil {
			continue
		}
		body := f.Reply
		if f.Addressed && sha != "" {
			body = fmt.Sprintf("Addressed in %s.\n\n%s", sha, f.Reply)
		}
		threadReplies[threadID] = github.ThreadReply{Body: body, Resolve: f.Addressed}
	}
	return threadReplies
}

func (p *Pipeline) replyToConversation(ctx context.Context, ch watch.PRChanges, reply string, logger *slog.Logger) {
	authors := conversationCommentAuthors(ch)
	if !hasConversationComment(ch) {
		return
	}
	body := reply
	if len(authors) > 0 {
		body = strings.Join(authors, " ") + "\n\n" + reply
	}
	if err := p.gh.PostComment(ctx, ch.PR.URL, body); err != nil {
		logger.Warn("post conversation reply failed", "err", err)
	}
}

func shouldPostFallbackComment(ch watch.PRChanges, threadReplyCount int) bool {
	return threadReplyCount == 0 && len(ch.Events) > 0
}

func hasConversationComment(ch watch.PRChanges) bool {
	for _, ev := range ch.Events {
		if ev.Type == watch.EventComment && ev.Path == "" {
			return true
		}
	}
	return false
}

func conversationCommentAuthors(ch watch.PRChanges) []string {
	seen := map[string]bool{}
	var mentions []string
	for _, ev := range ch.Events {
		if ev.Type != watch.EventComment || ev.Path != "" || ev.Author.Login == "" {
			continue
		}
		if seen[ev.Author.Login] {
			continue
		}
		seen[ev.Author.Login] = true
		mentions = append(mentions, "@"+ev.Author.Login)
	}
	return mentions
}

func engagementSummary(ch watch.PRChanges) string {
	hasFeedback := len(ch.Events) > 0
	hasCI := ch.CIFailure != nil
	switch {
	case hasFeedback && hasCI:
		return "addressing review + CI"
	case hasCI:
		return "fixing CI"
	default:
		return "addressing review"
	}
}

func prRepoOwnerRepo(prURL string) (string, error) {
	u, err := url.Parse(prURL)
	if err != nil {
		return "", fmt.Errorf("parse PR URL %q: %w", prURL, err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("PR URL path too short: %q", u.Path)
	}
	return parts[0] + "/" + parts[1], nil
}

func identifierFromBranch(branch, prURL string) string {
	if !strings.HasPrefix(branch, "noctra/") {
		return ""
	}
	if suffix, ok := sweep.TaskSuffixFromBranch(branch); ok {
		if ownerRepo, err := prRepoOwnerRepo(prURL); err == nil {
			return sweep.SweepIdentifier(repo.Slug(ownerRepo), suffix)
		}
	}
	return strings.ToUpper(strings.TrimPrefix(branch, "noctra/"))
}

func displayName(identifier string) string {
	if repoSlug, task, ok := sweep.ParseSweepIdentifier(identifier); ok {
		return fmt.Sprintf("Sweep: %s on %s", task, repoSlug)
	}
	return identifier
}

func iterationCIRunURL(ch watch.PRChanges) string {
	if ch.CIFailure == nil || len(ch.CIFailure.FailedChecks) == 0 {
		return ""
	}
	return ch.CIFailure.FailedChecks[0].URL()
}

func capReason(reasoning, ciRunURL string) string {
	summary := strings.TrimSpace(strings.SplitN(strings.TrimSpace(reasoning), "\n", 2)[0])
	if r := []rune(summary); len(r) > 300 {
		summary = string(r[:300]) + "…"
	}
	var parts []string
	if summary != "" {
		parts = append(parts, summary)
	}
	if ciRunURL != "" {
		parts = append(parts, "Failing CI: "+ciRunURL)
	}
	return strings.Join(parts, "\n")
}
