package sweep

import (
	"fmt"
	"time"
)

func PromptFor(task Task, repoPath string, timeout time.Duration) string {
	return task.Prompt(repoPath) + TimeLimitSection(timeout)
}

func TimeLimitSection(timeout time.Duration) string {
	limit := int(timeout / time.Minute)
	return fmt.Sprintf(`

## Time limit

This run is stopped after %d minutes, finished or not, and installs, builds and tests all count. Run date before you start and again before each build or test run, and be finished by minute %d.

- If the time left will not cover another build or test run, stop there. Keep what you have verified and report what you could not.
- If a check fails for a reason your change did not cause (a container that does not start, a dropped connection, a missing toolchain), do not diagnose it and do not run it again. Keep the change if every other check passes, and name the check that could not run and its error in your summary. CI runs it on the PR.`, limit, limit*3/4)
}
