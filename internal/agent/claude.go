package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
)

type claudeBackend struct{}

func (claudeBackend) Name() string     { return "claude" }
func (claudeBackend) Label() string    { return "Claude Code" }
func (claudeBackend) CLI() string      { return "claude" }
func (claudeBackend) CoAuthor() string { return "Claude <noreply@anthropic.com>" }

func (b claudeBackend) Run(ctx context.Context, opts RunOptions) (Usage, error) {
	var env []string
	if opts.UseAgentTeams {
		env = append(os.Environ(), "CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS=1")
	}

	usage, _, err := runCLI(ctx, b.CLI(), claudeStreamArgs(opts), env, opts, &claudeParser{})
	return usage, err
}

func claudeStreamArgs(opts RunOptions) []string {
	args := []string{"--dangerously-skip-permissions"}
	if opts.NoTools {
		args = []string{"--tools", "", "--strict-mcp-config"}
	}
	args = append(args,
		"--print",
		"--output-format", "stream-json",
		"--verbose",
	)
	args = append(args, modelArgs("--model", opts)...)
	args = append(args, claudePluginArgs(opts)...)
	return append(args, "-p", opts.Prompt)
}

func claudePluginArgs(opts RunOptions) []string {
	args := make([]string, 0, 2*len(opts.PluginDirs))
	for _, dir := range opts.PluginDirs {
		args = append(args, "--plugin-dir", dir)
	}
	return args
}

type claudeStreamEvent struct {
	Type         string                `json:"type"`
	Subtype      string                `json:"subtype"`
	Result       string                `json:"result"`
	TotalCostUSD float64               `json:"total_cost_usd"`
	Model        string                `json:"model"`
	ModelUsage   map[string]modelShare `json:"modelUsage"`
	Usage        claudeUsage           `json:"usage"`
	Outcome      string                `json:"outcome"`
	RateLimit    struct {
		Status string `json:"status"`
	} `json:"rate_limit_info"`
	Message struct {
		ID      string      `json:"id"`
		Model   string      `json:"model"`
		Usage   claudeUsage `json:"usage"`
		Content []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

type claudeUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

func (u claudeUsage) count() tokenCount {
	return tokenCount{
		Input:      u.InputTokens,
		CacheWrite: u.CacheCreationInputTokens,
		CacheRead:  u.CacheReadInputTokens,
		Output:     u.OutputTokens,
	}
}

type streamTail struct {
	lines [][]byte
	size  int
}

const streamTailMax = 16 << 10

func (t *streamTail) add(line []byte) {
	l := slices.Clone(line)
	t.lines = append(t.lines, l)
	t.size += len(l)
	for t.size > streamTailMax && len(t.lines) > 1 {
		t.size -= len(t.lines[0])
		t.lines = t.lines[1:]
	}
}

func (t *streamTail) String() string {
	return string(bytes.Join(t.lines, []byte("\n")))
}

var claudeProgressSubtypes = map[string]bool{
	"init":                     true,
	"thinking_tokens":          true,
	"task_started":             true,
	"task_progress":            true,
	"task_updated":             true,
	"task_notification":        true,
	"background_tasks_changed": true,
	"hook_started":             true,
	"hook_progress":            true,
}

func tailWorthy(ev claudeStreamEvent) bool {
	switch ev.Type {
	case "assistant", "user", "tool_progress":
		return false
	case "rate_limit_event":
		return ev.RateLimit.Status != "allowed"
	case "system":
		if ev.Subtype == "hook_response" {
			return ev.Outcome != "success"
		}
		return !claudeProgressSubtypes[ev.Subtype]
	case "result":
		return ev.Result == ""
	}
	return true
}

type claudeParser struct {
	result string
	tail   streamTail
}

func (p *claudeParser) feed(line []byte, meter *usageMeter) string {
	var ev claudeStreamEvent
	if json.Unmarshal(line, &ev) != nil {
		p.tail.add(line)
		return ""
	}
	if tailWorthy(ev) {
		p.tail.add(line)
	}
	switch ev.Type {
	case "assistant":
		meter.call(ev.Message.ID, ev.Message.Model, ev.Message.Usage.count())
		var tools []string
		for _, c := range ev.Message.Content {
			if c.Type == "tool_use" {
				tools = append(tools, toolCallLine(c.Name, c.Input))
			}
		}
		return strings.Join(tools, "\n")
	case "result":
		meter.final(ev.Usage.count(), ev.TotalCostUSD, primaryModel(ev.ModelUsage))
		p.result = ev.Result
	}
	return ""
}

func (p *claudeParser) response() string { return p.result }

func (p *claudeParser) diagnostics() string {
	if p.tail.size == 0 {
		return ""
	}
	return "[noctra] non-result stream events:\n" + p.tail.String()
}

var claudeRateLimitRe = regexp.MustCompile(`(?i)rate.limit|usage.limit|exceeded.*limit|too many requests`)

func (claudeBackend) HasRateLimit(output string) bool {
	return claudeRateLimitRe.MatchString(withoutToolLines(output))
}
