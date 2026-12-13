package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

type codexBackend struct{}

func (codexBackend) Name() string     { return "codex" }
func (codexBackend) Label() string    { return "OpenAI Codex" }
func (codexBackend) CLI() string      { return "codex" }
func (codexBackend) CoAuthor() string { return "Codex <noreply@openai.com>" }

func (b codexBackend) Run(ctx context.Context, opts RunOptions) (Usage, error) {
	defer stageSkills(opts)()
	usage, _, err := runCLI(ctx, b.CLI(), codexArgs(opts), nil, opts, &codexParser{})
	if usage.Model == "" {
		usage.Model = codexModel(opts)
	}
	return usage, err
}

var codexConfigModelRe = regexp.MustCompile(`(?m)^[ \t]*model[ \t]*=[ \t]*"([^"]+)"`)

func codexModel(opts RunOptions) string {
	if opts.Model != "" {
		return opts.Model
	}
	if opts.NoTools {
		return ""
	}
	home := os.Getenv("CODEX_HOME")
	if home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		home = filepath.Join(userHome, ".codex")
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return ""
	}
	return codexConfigModel(string(raw))
}

func codexConfigModel(config string) string {
	topLevel, _, _ := strings.Cut("\n"+config, "\n[")
	if m := codexConfigModelRe.FindStringSubmatch(topLevel); m != nil {
		return m[1]
	}
	return ""
}

type codexEvent struct {
	Type    string          `json:"type"`
	Message string          `json:"message"`
	Item    json.RawMessage `json:"item"`
	Usage   *struct {
		InputTokens           int64 `json:"input_tokens"`
		CachedInputTokens     int64 `json:"cached_input_tokens"`
		CacheWriteInputTokens int64 `json:"cache_write_input_tokens"`
		OutputTokens          int64 `json:"output_tokens"`
	} `json:"usage"`
}

type codexItem struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Text string `json:"text"`
}

type codexParser struct {
	last      string
	toolsSeen map[string]bool
	turns     tokenCount
	diag      streamTail
}

func (p *codexParser) feed(line []byte, meter *usageMeter) string {
	var ev codexEvent
	if json.Unmarshal(line, &ev) != nil {
		p.diag.add(line)
		return ""
	}
	switch ev.Type {
	case "item.started", "item.completed":
		return p.item(ev, line)
	case "turn.completed":
		if u := ev.Usage; u != nil {
			p.turns = p.turns.plus(tokenCount{
				Input:      max(u.InputTokens-u.CachedInputTokens-u.CacheWriteInputTokens, 0),
				CacheWrite: u.CacheWriteInputTokens,
				CacheRead:  u.CachedInputTokens,
				Output:     u.OutputTokens,
			})
			meter.final(p.turns, 0, "")
		}
	case "thread.started", "turn.started":
	default:
		p.diag.add(line)
	}
	return ""
}

func (p *codexParser) item(ev codexEvent, line []byte) string {
	var it codexItem
	if json.Unmarshal(ev.Item, &it) != nil {
		p.diag.add(line)
		return ""
	}
	switch it.Type {
	case "agent_message":
		if ev.Type == "item.completed" && it.Text != "" {
			p.last = it.Text
		}
		return ""
	case "reasoning", "todo_list":
		return ""
	case "error":
		p.diag.add(line)
		return ""
	}
	if p.toolsSeen == nil {
		p.toolsSeen = map[string]bool{}
	}
	if it.ID == "" || p.toolsSeen[it.ID] {
		return ""
	}
	p.toolsSeen[it.ID] = true
	return toolCallLine(it.Type, ev.Item)
}

func (p *codexParser) response() string { return p.last }

func (p *codexParser) diagnostics() string { return p.diag.String() }

func codexArgs(opts RunOptions) []string {
	args := []string{"exec", "--json", "--dangerously-bypass-approvals-and-sandbox"}
	if opts.NoTools {
		args = append([]string{"exec", "--json", "--sandbox", "read-only", "--skip-git-repo-check", "--ignore-user-config"}, codexNoToolsArgs()...)
	}
	args = append(args, modelArgs("--model", opts)...)
	return append(args, opts.Prompt)
}

var codexToolFeatures = []string{
	"shell_tool", "unified_exec", "apps", "plugins",
	"browser_use", "computer_use", "in_app_browser", "view_image", "image_generation",
}

func codexNoToolsArgs() []string {
	args := make([]string, 0, 2*len(codexToolFeatures)+2)
	for _, f := range codexToolFeatures {
		args = append(args, "--disable", f)
	}
	return append(args, "-c", `web_search="disabled"`)
}

var codexRateLimitRe = regexp.MustCompile(`(?i)rate.?limit|usage.?limit|quota|exceeded.*limit|too many requests`)

func (codexBackend) HasRateLimit(output string) bool {
	return codexRateLimitRe.MatchString(withoutToolLines(output))
}
