package pipeline

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/github"
	"github.com/onelastcommit/noctra/internal/repo"
	"github.com/onelastcommit/noctra/internal/source"
)

func abortedTicket(t *testing.T) (ticketSalvage, string) {
	t.Helper()
	clone, origin := cloneWithBareOrigin(t)
	gitMust(t, clone, "checkout", "-q", "-b", "noctra/eng-548")
	backend, err := agent.New("claude")
	if err != nil {
		t.Fatal(err)
	}
	return ticketSalvage{
		issue:    source.Ticket{Identifier: "ENG-548", Title: "Pause flow", URL: "https://linear.app/x/issue/ENG-548"},
		resolved: repo.Resolved{Path: clone, MainBranch: "main"},
		worktree: repo.Worktree{Path: clone, Branch: "noctra/eng-548"},
		backend:  backend,
		reason:   "hit the per-run token ceiling",
		logger:   slog.Default(),
	}, origin
}

func TestSalvageTicketWork_PushesUncommittedWork(t *testing.T) {
	s, origin := abortedTicket(t)
	if err := os.WriteFile(filepath.Join(s.worktree.Path, "pause.ts"), []byte("export const pause = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	(&Pipeline{}).salvageTicketWork(context.Background(), s)

	subject := gitMust(t, origin, "log", "-1", "--format=%s", "noctra/eng-548")
	if !strings.Contains(subject, "ENG-548") || !strings.Contains(subject, "partial") {
		t.Fatalf("pushed commit subject = %q, want the ticket and \"partial\"", subject)
	}
	if files := gitMust(t, origin, "show", "--name-only", "--format=", "noctra/eng-548"); files != "pause.ts" {
		t.Fatalf("pushed files = %q, want pause.ts", files)
	}
}

func TestSalvageTicketWork_PushesCommitsTheAgentMade(t *testing.T) {
	s, origin := abortedTicket(t)
	commitFile(t, s.worktree.Path, "store.ts", "feat: pause store")

	(&Pipeline{}).salvageTicketWork(context.Background(), s)

	if got := gitMust(t, origin, "log", "-1", "--format=%s", "noctra/eng-548"); got != "feat: pause store" {
		t.Fatalf("pushed head = %q, want the agent's own commit", got)
	}
}

func TestSalvageTicketWork_NothingToSave(t *testing.T) {
	s, origin := abortedTicket(t)

	if got := (&Pipeline{}).salvageTicketWork(context.Background(), s); got != "" {
		t.Fatalf("salvage URL = %q, want none", got)
	}
	if out := gitMust(t, origin, "branch", "--list", "noctra/eng-548"); out != "" {
		t.Fatalf("no branch should be pushed when there is no work, got %q", out)
	}
}

func TestSalvagedTicketPRBody_IsClaimedByTheWatcher(t *testing.T) {
	body := salvagedTicketPRBody(source.Ticket{Title: "Pause flow", URL: "u"}, "timed out", "", "Claude")
	if !strings.Contains(body, github.NoctraPRBodyMarker) {
		t.Fatal("the draft must carry the Noctra marker so later runs and the watcher recognise it")
	}
	if !strings.Contains(body, "UNVERIFIED") || !strings.Contains(body, "timed out") {
		t.Fatal("the draft must say why it stopped and that it is unverified")
	}
}

func TestSalvageNote(t *testing.T) {
	if salvageNote("") != "" {
		t.Fatal("no PR, no note")
	}
	if !strings.Contains(salvageNote("https://github.com/o/r/pull/1"), "https://github.com/o/r/pull/1") {
		t.Fatal("the note should link the draft PR")
	}
}
