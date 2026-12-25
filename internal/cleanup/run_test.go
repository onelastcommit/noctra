package cleanup

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/onelastcommit/noctra/internal/config"
)

const fakeGH = `#!/bin/sh
for arg in "$@"; do
  case "$arg" in
    noctra/open) echo '[{"number":7}]'; exit 0 ;;
    noctra/lookup-fails) echo 'gh: not logged in' >&2; exit 1 ;;
  esac
done
echo '[]'
`

func isolateGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")
}

func installFakeGH(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(fakeGH), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

func commitFile(t *testing.T, repoDir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(repoDir, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, repoDir, "add", name)
	git(t, repoDir, "commit", "-q", "-m", "add "+name)
}

func newRepo(t *testing.T, mergedBranches, unmergedBranches []string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	commitFile(t, dir, "README.md")
	for _, b := range mergedBranches {
		git(t, dir, "branch", b)
	}
	for _, b := range unmergedBranches {
		git(t, dir, "checkout", "-q", "-b", b, "main")
		commitFile(t, dir, strings.ReplaceAll(b, "/", "-")+".txt")
	}
	git(t, dir, "checkout", "-q", "main")
	return dir
}

func addOrigin(t *testing.T, repoDir string) {
	t.Helper()
	git(t, repoDir, "remote", "add", "origin", "https://github.com/owner/repo.git")
	git(t, repoDir, "config", "url."+filepath.Join(t.TempDir(), "unreachable")+".insteadOf", "https://github.com/owner/repo.git")
}

func branchesOf(t *testing.T, repoDir string) []string {
	t.Helper()
	names := strings.Fields(git(t, repoDir, "for-each-ref", "--format=%(refname:short)", "refs/heads"))
	sort.Strings(names)
	return names
}

func writeAged(t *testing.T, path string, age time.Duration) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
}

func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func answerPrompts(t *testing.T, answers string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(answers), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = original
		_ = f.Close()
	})
}

func cleanupConfig(t *testing.T, repoDir string) *config.Config {
	t.Helper()
	base := t.TempDir()
	cfg := &config.Config{
		RepoPath:     repoDir,
		ReposBase:    filepath.Join(base, "repos"),
		MainBranch:   "main",
		WorktreeBase: filepath.Join(base, "worktrees"),
		LogDir:       filepath.Join(base, "logs"),
	}
	for _, d := range []string{cfg.WorktreeBase, cfg.LogDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func TestFilterBranches(t *testing.T) {
	raw := "  feat/a\n* main\n\n   \n  noctra/eng-1\n"
	got := filterBranches(raw, func(name string) bool { return name != "feat/a" })
	if want := []string{"main", "noctra/eng-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("filterBranches = %v, want %v", got, want)
	}
}

func TestMergedSkipsProtectedBranches(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, []string{"feat/done", "noctra/eng-1", "staging", "master"}, []string{"feat/wip"})

	got := merged(context.Background(), dir, "main")
	if want := []string{"feat/done", "noctra/eng-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("merged = %v, want %v", got, want)
	}
}

func TestMergedUnknownMainBranch(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, []string{"feat/done"}, nil)

	if got := merged(context.Background(), dir, "trunk"); got != nil {
		t.Errorf("merged = %v, want nil", got)
	}
	if got := unmergedNoctra(context.Background(), dir, "trunk"); got != nil {
		t.Errorf("unmergedNoctra = %v, want nil", got)
	}
}

func TestUnmergedNoctraIgnoresHumanBranches(t *testing.T) {
	isolateGit(t)
	dir := newRepo(t, []string{"noctra/merged"}, []string{"feat/wip", "noctra/eng-2", "noctra-lookalike"})

	got := unmergedNoctra(context.Background(), dir, "main")
	if want := []string{"noctra/eng-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("unmergedNoctra = %v, want %v", got, want)
	}
}

func TestPartitionByOpenPR(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t, nil, nil)
	addOrigin(t, dir)

	withPR, safe := partitionByOpenPR(context.Background(), dir,
		[]string{"noctra/open", "noctra/abandoned", "noctra/lookup-fails"})
	if want := []string{"noctra/open", "noctra/lookup-fails"}; !reflect.DeepEqual(withPR, want) {
		t.Errorf("withPR = %v, want %v", withPR, want)
	}
	if want := []string{"noctra/abandoned"}; !reflect.DeepEqual(safe, want) {
		t.Errorf("safe = %v, want %v", safe, want)
	}
}

func TestPartitionByOpenPRWithoutOrigin(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t, nil, nil)

	withPR, safe := partitionByOpenPR(context.Background(), dir, []string{"noctra/abandoned"})
	if want := []string{"noctra/abandoned"}; !reflect.DeepEqual(withPR, want) {
		t.Errorf("withPR = %v, want %v", withPR, want)
	}
	if len(safe) != 0 {
		t.Errorf("safe = %v, want none", safe)
	}
}

func TestWorktreeDirs(t *testing.T) {
	base := t.TempDir()
	if err := os.Mkdir(filepath.Join(base, "ENG-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := worktreeDirs(base)
	if want := []string{filepath.Join(base, "ENG-1")}; !reflect.DeepEqual(got, want) {
		t.Errorf("worktreeDirs = %v, want %v", got, want)
	}
	if got := worktreeDirs(filepath.Join(base, "missing")); got != nil {
		t.Errorf("worktreeDirs on a missing base = %v, want nil", got)
	}
}

func TestLogsOlderThan(t *testing.T) {
	dir := t.TempDir()
	writeAged(t, filepath.Join(dir, "old.log"), 8*24*time.Hour)
	writeAged(t, filepath.Join(dir, "recent.log"), 6*24*time.Hour)
	writeAged(t, filepath.Join(dir, "old.txt"), 30*24*time.Hour)
	if err := os.Mkdir(filepath.Join(dir, "archive.log"), 0o755); err != nil {
		t.Fatal(err)
	}
	ancient := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "archive.log"), ancient, ancient); err != nil {
		t.Fatal(err)
	}

	got := logsOlderThan(dir, 7*24*time.Hour)
	if want := []string{filepath.Join(dir, "old.log")}; !reflect.DeepEqual(got, want) {
		t.Errorf("logsOlderThan = %v, want %v", got, want)
	}
	if got := logsOlderThan(filepath.Join(dir, "missing"), time.Hour); got != nil {
		t.Errorf("logsOlderThan on a missing dir = %v, want nil", got)
	}
}

func TestConfirm(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"y\n", true},
		{"  YES  \n", true},
		{"Y\n", true},
		{"n\n", false},
		{"\n", false},
		{"yep\n", false},
		{"", false},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			in := bufio.NewScanner(strings.NewReader(tc.input))
			if got := confirm(in, "Delete?"); got != tc.want {
				t.Errorf("confirm(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

func TestRunWithoutRepos(t *testing.T) {
	cfg := cleanupConfig(t, "")

	err := Run(context.Background(), cfg, true)
	if err == nil || !strings.Contains(err.Error(), "no repos found") {
		t.Errorf("Run = %v, want a no-repos error", err)
	}
}

func TestRunForce(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t,
		[]string{"feat/done", "noctra/merged"},
		[]string{"feat/wip", "noctra/open", "noctra/abandoned", "noctra/lookup-fails"})
	addOrigin(t, dir)
	cfg := cleanupConfig(t, dir)
	if err := os.MkdirAll(filepath.Join(cfg.WorktreeBase, "ENG-1", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeAged(t, filepath.Join(cfg.LogDir, "ENG-1.log"), 8*24*time.Hour)
	writeAged(t, filepath.Join(cfg.LogDir, "ENG-2.log"), time.Hour)

	if err := Run(context.Background(), cfg, true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	want := []string{"feat/wip", "main", "noctra/lookup-fails", "noctra/open"}
	if got := branchesOf(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("branches after cleanup = %v, want %v", got, want)
	}
	if got := namesIn(t, cfg.WorktreeBase); len(got) != 0 {
		t.Errorf("worktrees left behind: %v", got)
	}
	if got, want := namesIn(t, cfg.LogDir), []string{"ENG-2.log"}; !reflect.DeepEqual(got, want) {
		t.Errorf("logs after cleanup = %v, want %v", got, want)
	}
}

func TestRunKeepsUnmergedBranchWithoutOrigin(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t, nil, []string{"noctra/abandoned"})
	cfg := cleanupConfig(t, dir)

	if err := Run(context.Background(), cfg, true); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got, want := branchesOf(t, dir), []string{"main", "noctra/abandoned"}; !reflect.DeepEqual(got, want) {
		t.Errorf("branches after cleanup = %v, want %v", got, want)
	}
}

func TestRunDeclinedPrompts(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t, []string{"feat/done"}, []string{"noctra/abandoned"})
	addOrigin(t, dir)
	cfg := cleanupConfig(t, dir)
	if err := os.Mkdir(filepath.Join(cfg.WorktreeBase, "ENG-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeAged(t, filepath.Join(cfg.LogDir, "ENG-1.log"), 8*24*time.Hour)
	answerPrompts(t, "n\nno\n\n")

	if err := Run(context.Background(), cfg, false); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got, want := branchesOf(t, dir), []string{"feat/done", "main", "noctra/abandoned"}; !reflect.DeepEqual(got, want) {
		t.Errorf("branches after cleanup = %v, want %v", got, want)
	}
	if got, want := namesIn(t, cfg.WorktreeBase), []string{"ENG-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("worktrees after cleanup = %v, want %v", got, want)
	}
	if got, want := namesIn(t, cfg.LogDir), []string{"ENG-1.log"}; !reflect.DeepEqual(got, want) {
		t.Errorf("logs after cleanup = %v, want %v", got, want)
	}
}

func TestRunConfirmsEachStepSeparately(t *testing.T) {
	isolateGit(t)
	installFakeGH(t)
	dir := newRepo(t, []string{"feat/done"}, []string{"noctra/abandoned"})
	addOrigin(t, dir)
	cfg := cleanupConfig(t, dir)
	if err := os.Mkdir(filepath.Join(cfg.WorktreeBase, "ENG-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeAged(t, filepath.Join(cfg.LogDir, "ENG-1.log"), 8*24*time.Hour)
	answerPrompts(t, "n\ny\nn\nyes\n")

	if err := Run(context.Background(), cfg, false); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if got, want := branchesOf(t, dir), []string{"feat/done", "main"}; !reflect.DeepEqual(got, want) {
		t.Errorf("branches after cleanup = %v, want %v", got, want)
	}
	if got, want := namesIn(t, cfg.WorktreeBase), []string{"ENG-1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("worktrees after cleanup = %v, want %v", got, want)
	}
	if got := namesIn(t, cfg.LogDir); len(got) != 0 {
		t.Errorf("logs left behind: %v", got)
	}
}
