package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/onelastcommit/noctra/internal/ghauth"
	"github.com/onelastcommit/noctra/internal/plugins"
)

var ErrTimedOut = errors.New("agent timed out")

var ErrTokenCapExceeded = errors.New("per-run token ceiling exceeded")

func modelArgs(flag string, opts RunOptions) []string {
	if opts.Model == "" {
		return nil
	}
	return []string{flag, opts.Model}
}

func stageSkills(opts RunOptions) func() {
	cleanup, err := plugins.Stage(opts.Workdir, opts.PluginDirs)
	if err != nil {
		slog.Warn("could not stage every agent skill; running with what was staged", "workdir", opts.Workdir, "err", err)
	}
	return cleanup
}

func childEnv(env []string, opts RunOptions) []string {
	if len(opts.Env) == 0 {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	return ghauth.MergeEnv(env, opts.Env)
}

func New(name string) (Backend, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "claude":
		return claudeBackend{}, nil
	case "codex":
		return codexBackend{}, nil
	case "copilot":
		return copilotBackend{}, nil
	case "antigravity":
		return antigravityBackend{}, nil
	default:
		return nil, fmt.Errorf("unknown agent backend %q (want \"claude\", \"codex\", \"copilot\", or \"antigravity\")", name)
	}
}

func runCLI(ctx context.Context, bin string, args, env []string, opts RunOptions, parser streamParser) (Usage, string, error) {
	runCtx, cancel := context.WithCancel(ctx)
	if opts.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, opts.Timeout)
	}
	defer cancel()

	logF, err := openRunLog(ctx, opts)
	if err != nil {
		return Usage{}, "", err
	}
	defer logF.Close()
	logW := &syncWriter{w: logF}

	meter := newUsageMeter(opts.MaxTokens, cancel)
	var (
		combined lockedBuffer
		stdout   bytes.Buffer
		parsing  *parsingWriter
	)
	cmd := exec.CommandContext(runCtx, bin, args...)
	cmd.Dir = opts.Workdir
	cmd.Stdout = io.MultiWriter(&stdout, &combined)
	if parser != nil {
		parsing = &parsingWriter{parser: parser, meter: meter, log: logW}
		cmd.Stdout = io.MultiWriter(parsing, &combined)
	}
	cmd.Stderr = io.MultiWriter(logW, &combined)
	if env := childEnv(env, opts); env != nil {
		cmd.Env = env
	}

	err = cmd.Run()
	if parsing != nil {
		parsing.flush()
		writeRunTrailer(logF, joinNonEmpty(parser.diagnostics(), meter.capNote()), parser.response())
	} else {
		writeRunTrailer(logF, "", stdout.String())
	}
	usage := meter.usage()
	output := combined.String()
	switch {
	case meter.tripped:
		return usage, output, meter.capErr()
	case err != nil && runCtx.Err() == context.DeadlineExceeded:
		return usage, output, fmt.Errorf("%w: %w", ErrTimedOut, err)
	}
	return usage, output, err
}

func joinNonEmpty(parts ...string) string {
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, strings.TrimSpace(p))
		}
	}
	return strings.Join(kept, "\n\n")
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func openRunLog(ctx context.Context, opts RunOptions) (*os.File, error) {
	logF, err := os.OpenFile(opts.LogFile, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open log: %w", err)
	}
	branch, _ := currentBranch(ctx, opts.Workdir)
	fmt.Fprintf(logF, "DEBUG: pwd = %s\nDEBUG: branch = %s\n", opts.Workdir, branch)
	return logF, nil
}

func writeRunTrailer(w io.Writer, diagnostics, response string) {
	if d := strings.TrimSpace(diagnostics); d != "" {
		fmt.Fprintln(w, d)
	}
	writeResponseBlock(w, response)
}

func writeResponseBlock(w io.Writer, response string) {
	fmt.Fprintln(w, ResponseHeader)
	if r := strings.TrimRight(response, "\n"); r != "" {
		fmt.Fprintln(w, r)
	}
}

func currentBranch(ctx context.Context, workdir string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "branch", "--show-current")
	cmd.Dir = workdir
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return string(trimNL(out)), nil
}

func trimNL(b []byte) []byte {
	for len(b) > 0 && (b[len(b)-1] == '\n' || b[len(b)-1] == '\r') {
		b = b[:len(b)-1]
	}
	return b
}
