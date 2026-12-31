package authcheck

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/onelastcommit/noctra/internal/ghauth"
	"github.com/onelastcommit/noctra/internal/github"
)

type fakeExec map[string]struct {
	out string
	err error
}

func (f fakeExec) run(_ context.Context, name string, args ...string) (string, error) {
	r, ok := f[name+" "+strings.Join(args, " ")]
	if !ok {
		return "", errors.New("unexpected command")
	}
	return r.out, r.err
}

func noEnv(string) string { return "" }

func runOne(c Check) Result {
	return RunAll(context.Background(), []Check{c})[0]
}

func TestAgentCLI_Claude(t *testing.T) {
	cases := []struct {
		name   string
		out    string
		err    error
		wantOK bool
	}{
		{"logged in", `{"loggedIn": true, "authMethod": "claude.ai"}`, nil, true},
		{"logged out", `{"loggedIn": false}`, errors.New("exit status 1"), false},
		{"noise around json", "warning: update available\n{\"loggedIn\": true}\n", nil, true},
		{"command missing", "", errors.New("executable file not found"), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ex := fakeExec{"claude auth status --json": {c.out, c.err}}
			r := runOne(AgentCLI("claude", "Claude Code", ex.run, noEnv))
			if r.OK != c.wantOK {
				t.Fatalf("OK = %v, want %v (%+v)", r.OK, c.wantOK, r)
			}
			if !r.OK && !strings.Contains(r.Fix, "claude auth login") {
				t.Errorf("Fix should name the login command, got %q", r.Fix)
			}
			if r.Name != "Claude Code" {
				t.Errorf("Name = %q", r.Name)
			}
		})
	}
}

func TestAgentCLI_ClaudeAPIKeySkipsProbe(t *testing.T) {
	env := func(k string) string {
		if k == "ANTHROPIC_API_KEY" {
			return "sk-ant-x"
		}
		return ""
	}
	if r := runOne(AgentCLI("claude", "Claude Code", fakeExec{}.run, env)); !r.OK {
		t.Fatalf("API key should count as authenticated, got %+v", r)
	}
}

func TestAgentCLI_Codex(t *testing.T) {
	ok := fakeExec{"codex login status": {"Logged in using ChatGPT", nil}}
	if r := runOne(AgentCLI("codex", "Codex", ok.run, noEnv)); !r.OK {
		t.Fatalf("want OK, got %+v", r)
	}
	bad := fakeExec{"codex login status": {"Not logged in", errors.New("exit status 1")}}
	r := runOne(AgentCLI("codex", "Codex", bad.run, noEnv))
	if r.OK || r.Detail != "Not logged in" {
		t.Fatalf("want failure with CLI output as detail, got %+v", r)
	}
}

func TestAgentCLI_Copilot(t *testing.T) {
	classic := fakeExec{"gh auth token": {"ghp_abc\n", nil}}
	if r := runOne(AgentCLI("copilot", "Copilot", classic.run, noEnv)); r.OK {
		t.Fatalf("classic PAT should fail, got %+v", r)
	}
	oauth := fakeExec{"gh auth token": {"gho_abc\n", nil}}
	if r := runOne(AgentCLI("copilot", "Copilot", oauth.run, noEnv)); !r.OK {
		t.Fatalf("OAuth token should pass, got %+v", r)
	}
}

func TestAgentCLI_Antigravity(t *testing.T) {
	out := fakeExec{"agy login --status": {"Error: not signed in; run 'agy login' to sign in\n", errors.New("exit status 1")}}
	r := runOne(AgentCLI("antigravity", "Antigravity", out.run, noEnv))
	if r.OK || r.Skipped || !strings.Contains(r.Detail, "not signed in") || !strings.Contains(r.Fix, "agy login") {
		t.Fatalf("want a failure carrying agy's message, got %+v", r)
	}
	in := fakeExec{"agy login --status": {"Signed in as someone (Google OAuth).\n", nil}}
	if r := runOne(AgentCLI("antigravity", "Antigravity", in.run, noEnv)); !r.OK {
		t.Fatalf("signed in should pass, got %+v", r)
	}
}

func TestGitHubCLI(t *testing.T) {
	bad := fakeExec{"gh auth status": {"github.com\n  X Failed to log in to github.com using token (GH_TOKEN)\n", errors.New("exit status 1")}}
	r := runOne(GitHubCLI(bad.run))
	if r.OK || !strings.Contains(r.Detail, "Failed to log in") {
		t.Fatalf("want failure carrying gh's message, got %+v", r)
	}
}

func TestGitHubApp(t *testing.T) {
	repos := func(context.Context) []string { return []string{"o/r"} }
	none := func(context.Context) []string { return nil }
	healthy := func(context.Context) error { return nil }
	minted := func(context.Context, string) error { return nil }
	revoked := func(context.Context, string) error { return errors.New("instance not linked") }

	if r := runOne(GitHubApp(minted, healthy, repos)); !r.OK {
		t.Fatalf("want OK, got %+v", r)
	}
	if r := runOne(GitHubApp(revoked, healthy, repos)); r.OK || !strings.Contains(r.Fix, "github login") {
		t.Fatalf("revoked link should fail with a login fix, got %+v", r)
	}
	if r := runOne(GitHubApp(revoked, healthy, none)); !r.OK {
		t.Fatalf("with no repos only service health is checked, got %+v", r)
	}
}

func TestLinear(t *testing.T) {
	r := runOne(Linear(func(context.Context) (string, error) { return "", errors.New("401 authentication required") }))
	if r.OK || !strings.Contains(r.Detail, "401") {
		t.Fatalf("want failure, got %+v", r)
	}
}

func TestTracker(t *testing.T) {
	tr := NewTracker()
	bad := []Result{{Name: "Claude Code", Detail: "not logged in"}, {Name: "Linear", OK: true}}

	if rep := tr.Observe(bad); len(rep.Failing) != 1 || rep.Failing[0].Name != "Claude Code" {
		t.Fatalf("first failure should alert, got %+v", rep)
	}
	if rep := tr.Observe(bad); len(rep.Reminders) != 1 || len(rep.Failing) != 0 {
		t.Fatalf("each later check while broken should remind, got %+v", rep)
	}
	good := []Result{{Name: "Claude Code", OK: true}, {Name: "Linear", OK: true}}
	if rep := tr.Observe(good); len(rep.Recovered) != 1 {
		t.Fatalf("recovery should be announced, got %+v", rep)
	}
	if rep := tr.Observe(good); !rep.Empty() {
		t.Fatalf("steady healthy state should be quiet, got %+v", rep)
	}
}

func TestTracker_IgnoresSkipped(t *testing.T) {
	tr := NewTracker()
	if rep := tr.Observe([]Result{{Name: "Antigravity", Skipped: true}}); !rep.Empty() {
		t.Fatalf("skipped checks should never alert, got %+v", rep)
	}
}

func TestGitHubApp_SkipsReposWithoutTheApp(t *testing.T) {
	repos := func(context.Context) []string { return []string{"old/moved", "o/r"} }
	healthy := func(context.Context) error { return nil }
	notInstalled := &ghauth.ServiceError{Status: 404, Code: "not_installed"}
	mint := func(_ context.Context, ownerRepo string) error {
		if ownerRepo == "old/moved" {
			return notInstalled
		}
		return nil
	}
	if r := runOne(GitHubApp(mint, healthy, repos)); !r.OK {
		t.Fatalf("a moved repository is the Repositories check's job, not a broken link, got %+v", r)
	}

	allMissing := func(context.Context, string) error { return notInstalled }
	if r := runOne(GitHubApp(allMissing, healthy, repos)); !r.OK {
		t.Fatalf("with no installed repository only service health is checked, got %+v", r)
	}
}

func TestRepositories(t *testing.T) {
	repos := func(context.Context) []string {
		return []string{"o/fine", "Old/Moved", "o/gone", "o/noapp", "o/Case"}
	}
	lookup := func(_ context.Context, ownerRepo string) (string, error) {
		switch ownerRepo {
		case "Old/Moved":
			return "new/moved", nil
		case "o/gone":
			return "", fmt.Errorf("%w: gh: Not Found (HTTP 404)", github.ErrRepoNotFound)
		case "o/noapp":
			return "", fmt.Errorf("GitHub App token for o/noapp: %w", github.ErrAppNotInstalled)
		case "o/Case":
			return "o/case", nil
		}
		return ownerRepo, nil
	}

	r := runOne(Repositories(lookup, repos))
	if r.OK || r.Fix == "" {
		t.Fatalf("want a failure with a fix, got %+v", r)
	}
	for _, want := range []string{"3 of 5", "Old/Moved moved to new/moved", "o/gone: not found", "o/noapp: noctra-agent is not installed"} {
		if !strings.Contains(r.Detail, want) {
			t.Errorf("detail missing %q: %s", want, r.Detail)
		}
	}
	if strings.Contains(r.Detail, "o/fine") || strings.Contains(r.Detail, "o/Case") {
		t.Errorf("healthy repositories (case-insensitively) must not be listed: %s", r.Detail)
	}

	healthy := func(_ context.Context, ownerRepo string) (string, error) { return ownerRepo, nil }
	if r := runOne(Repositories(healthy, repos)); !r.OK {
		t.Fatalf("want OK, got %+v", r)
	}
}

func TestRepositories_CancelledRunIsSkippedNotFailed(t *testing.T) {
	repos := func(context.Context) []string { return []string{"o/r"} }
	lookup := func(ctx context.Context, _ string) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r := Repositories(lookup, repos).Run(ctx); !r.Skipped {
		t.Fatalf("a timed-out probe must not alert, got %+v", r)
	}
}

func unknownInstance() error {
	return &ghauth.ServiceError{Status: 401, Code: "unknown_instance", Message: "The request signature could not be verified."}
}

func TestGitHubApp_UnknownInstanceSaysTheLinkIsGone(t *testing.T) {
	repos := func(context.Context) []string { return []string{"o/r"} }
	healthy := func(context.Context) error { return nil }
	mint := func(context.Context, string) error { return unknownInstance() }

	r := runOne(GitHubApp(mint, healthy, repos))
	if r.OK || !strings.Contains(r.Detail, "unknown_instance") {
		t.Fatalf("want a failure naming the code, got %+v", r)
	}
	for _, unwanted := range []string{"o/r", "signature"} {
		if strings.Contains(r.Detail, unwanted) {
			t.Errorf("detail should describe the link, not %q: %s", unwanted, r.Detail)
		}
	}
	for _, want := range []string{"noctra restart", "noctra github login --force"} {
		if !strings.Contains(r.Fix, want) {
			t.Errorf("fix missing %q: %s", want, r.Fix)
		}
	}
}

func TestRepositories_BrokenLinkIsLeftToTheGitHubAppCheck(t *testing.T) {
	repos := func(context.Context) []string { return []string{"o/a", "o/b"} }
	lookup := func(_ context.Context, ownerRepo string) (string, error) {
		return "", fmt.Errorf("GitHub App token for %s: %w", ownerRepo, unknownInstance())
	}
	if r := runOne(Repositories(lookup, repos)); !r.Skipped {
		t.Fatalf("a rejected link says nothing about the repositories, got %+v", r)
	}
}

func TestRepositories_SharedErrorIsReportedOnce(t *testing.T) {
	repos := func(context.Context) []string { return []string{"o/a", "o/b", "o/c", "o/d", "o/e"} }
	lookup := func(_ context.Context, ownerRepo string) (string, error) {
		return "", fmt.Errorf("gh api repos/%s: exit status 1: HTTP 503", ownerRepo)
	}
	r := runOne(Repositories(lookup, repos))
	if r.OK || r.Skipped {
		t.Fatalf("want a failure, got %+v", r)
	}
	if n := strings.Count(r.Detail, "HTTP 503"); n != 1 {
		t.Errorf("shared error printed %d times, want once: %s", n, r.Detail)
	}
	for _, want := range []string{"5 of 5", "o/a, o/b, o/c and 2 more"} {
		if !strings.Contains(r.Detail, want) {
			t.Errorf("detail missing %q: %s", want, r.Detail)
		}
	}
	if r.Fix != "" {
		t.Errorf("the moved-repository fix does not apply here, got %q", r.Fix)
	}
}
