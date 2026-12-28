package sweep

import (
	"strings"
	"testing"
	"time"
)

func TestTimeLimitSectionTellsTheAgentItsDeadline(t *testing.T) {
	got := TimeLimitSection(40 * time.Minute)
	for _, want := range []string{
		"stopped after 40 minutes",
		"by minute 30",
		"do not diagnose it",
		"could not run",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("time limit section lost %q:\n%s", want, got)
		}
	}
}

func TestPromptForCarriesTheTimeLimitForEveryTask(t *testing.T) {
	for _, task := range Catalog() {
		got := PromptFor(task, "/tmp/repo", 25*time.Minute)
		if !strings.HasPrefix(got, task.Prompt("/tmp/repo")) {
			t.Errorf("task %q lost its own prompt", task.Name)
		}
		if !strings.Contains(got, "stopped after 25 minutes") {
			t.Errorf("task %q is not told when it will be stopped", task.Name)
		}
	}
}
