package pipeline

import (
	"strings"
	"sync"
	"testing"

	"github.com/onelastcommit/noctra/internal/agent"
	"github.com/onelastcommit/noctra/internal/sweep"
)

func digestJob(task, repoSlug string) sweep.Job {
	return sweep.Job{Task: sweep.Task{Name: task}, RepoSlug: repoSlug}
}

func TestSweepDigest_EmptyCycleSendsNothing(t *testing.T) {
	if msg := (&sweepDigest{}).message(); msg != "" {
		t.Fatalf("empty digest = %q, want nothing", msg)
	}
}

func TestSweepDigest_OneMessageWithPRsFirstAndQuietTasksGrouped(t *testing.T) {
	d := &sweepDigest{}
	d.add(sweepOutcome{job: digestJob("dead-code", "streaks"), kind: sweepNothingToDo, usage: agent.Usage{TotalTokens: 100_000, CostUSD: 0.5}})
	d.add(sweepOutcome{job: digestJob("bug-scan", "munin"), kind: sweepFailed, icon: "❌", status: "failed", detail: "exit status 1", usage: agent.Usage{TotalTokens: 200_000, CostUSD: 1}})
	d.add(sweepOutcome{job: digestJob("deps-update", "walkthrough"), kind: sweepAborted, icon: "🛑", status: "aborted", detail: "Ran out of time.", prURL: "https://github.com/o/w/pull/9"})
	d.add(sweepOutcome{job: digestJob("doc-drift", "cursus"), kind: sweepOpenedPR, icon: "✅", prURL: "https://github.com/o/c/pull/186", usage: agent.Usage{TotalTokens: 300_000, CostUSD: 2}})
	d.add(sweepOutcome{job: digestJob("deps-update", "site"), kind: sweepNothingToDo})

	msg := d.message()

	if !strings.HasPrefix(msg, "🧹 *Sweep finished*: 5 tasks, 1 PR\n") {
		t.Fatalf("header wrong:\n%s", msg)
	}
	order := []string{"pull/186", "deps-update on walkthrough: aborted", "Draft PR: https://github.com/o/w/pull/9", "bug-scan on munin: failed", "Nothing to change: dead-code on streaks, deps-update on site"}
	last := -1
	for _, want := range order {
		i := strings.Index(msg, want)
		if i < 0 {
			t.Fatalf("missing %q in:\n%s", want, msg)
		}
		if i < last {
			t.Fatalf("%q out of order in:\n%s", want, msg)
		}
		last = i
	}
	if !strings.Contains(msg, "~$3.50") {
		t.Fatalf("want the cycle's total cost, got:\n%s", msg)
	}
}

func TestSweepDigest_EscapesTaskAndRepoNames(t *testing.T) {
	d := &sweepDigest{}
	d.add(sweepOutcome{job: digestJob("lint-cleanup", "my_repo"), kind: sweepFailed, icon: "❌", status: "failed"})
	if msg := d.message(); !strings.Contains(msg, `my\_repo`) {
		t.Fatalf("repo name not escaped for Telegram:\n%s", msg)
	}
}

func TestSweepDigest_SafeForConcurrentTasks(t *testing.T) {
	d := &sweepDigest{}
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d.add(sweepOutcome{job: digestJob("t", "r"), kind: sweepNothingToDo})
		}()
	}
	wg.Wait()
	if !strings.Contains(d.message(), "20 tasks") {
		t.Fatalf("lost outcomes:\n%s", d.message())
	}
}
