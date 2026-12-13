package agent

import (
	"strings"
	"testing"
)

func feedUsage(t *testing.T, p streamParser, events string) Usage {
	t.Helper()
	meter := newUsageMeter(0, nil)
	for _, l := range strings.Split(strings.TrimSpace(events), "\n") {
		p.feed([]byte(l), meter)
	}
	return meter.usage()
}

func TestUsageMeter_CountsARepeatedCallOnce(t *testing.T) {
	m := newUsageMeter(0, nil)
	call := tokenCount{Input: 2, CacheWrite: 400, Output: 8}
	m.call("msg_1", "claude-opus-5-5", call)
	m.call("msg_1", "claude-opus-5-5", call)
	m.call("msg_2", "claude-opus-5-5", tokenCount{Input: 2, CacheWrite: 100, Output: 5})

	if got, want := m.usage().TotalTokens, int64((2+400+8)+(2+100+5)); got != want {
		t.Fatalf("TotalTokens = %d, want %d", got, want)
	}
}

func TestUsageMeter_CallsWithoutAnIDAllAdd(t *testing.T) {
	m := newUsageMeter(0, nil)
	m.call("", "", tokenCount{Input: 10})
	m.call("", "", tokenCount{Input: 10})
	if got := m.usage().TotalTokens; got != 20 {
		t.Fatalf("TotalTokens = %d, want 20", got)
	}
}

func TestUsageMeter_CacheReadsArePricedButNotCounted(t *testing.T) {
	m := newUsageMeter(0, nil)
	m.call("a", "claude-opus-5-5", tokenCount{Input: 10, CacheRead: 5_000_000, Output: 10})
	u := m.usage()
	if u.TotalTokens != 20 {
		t.Fatalf("TotalTokens = %d, want 20", u.TotalTokens)
	}
	if u.CostUSD < 1 {
		t.Fatalf("CostUSD = %v, want the 5M cache reads priced in", u.CostUSD)
	}
}

func TestUsageMeter_TripsTheCeilingOnceOnStreamedCalls(t *testing.T) {
	cancels := 0
	m := newUsageMeter(100, func() { cancels++ })
	m.call("a", "", tokenCount{Output: 60})
	if m.tripped {
		t.Fatal("tripped below the ceiling")
	}
	m.call("b", "", tokenCount{Output: 60})
	m.call("c", "", tokenCount{Output: 60})
	if !m.tripped || cancels != 1 {
		t.Fatalf("tripped = %v after %d cancels, want one cancel", m.tripped, cancels)
	}
}

func TestUsageMeter_AFinalTotalNeverTripsTheCeiling(t *testing.T) {
	m := newUsageMeter(100, func() { t.Fatal("a finished run must not be cancelled") })
	m.final(tokenCount{Output: 1_000}, 0, "")
	if m.tripped {
		t.Fatal("tripped on a final total")
	}
}

func TestUsageMeter_PrefersTheCLIsOwnTotalsCostAndModel(t *testing.T) {
	m := newUsageMeter(0, nil)
	m.call("a", "claude-haiku-5-5", tokenCount{Input: 1, Output: 1})
	m.final(tokenCount{Input: 8, CacheWrite: 50_369, CacheRead: 149_225, Output: 748}, 0.5, "claude-opus-5-5")
	u := m.usage()
	if u.InputTokens != 8+50_369 || u.OutputTokens != 748 || u.TotalTokens != 8+50_369+748 {
		t.Fatalf("usage = %+v", u)
	}
	if u.CostUSD != 0.5 || u.Model != "claude-opus-5-5" {
		t.Fatalf("cost %v model %q, want the CLI's own", u.CostUSD, u.Model)
	}
}

func TestUsageMeter_UnpricedModelsAreNotGuessed(t *testing.T) {
	m := newUsageMeter(0, nil)
	m.call("a", "gemini-3-pro", tokenCount{Input: 1_000_000})
	if got := m.usage().CostUSD; got != 0 {
		t.Fatalf("CostUSD = %v, want no estimate for a model without known prices", got)
	}
}

func TestCodexParser_UsageFromTurnCompleted(t *testing.T) {
	events := `{"type":"thread.started","thread_id":"01a2"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_2","type":"agent_message","text":"I'll read f.txt."}}
{"type":"item.started","item":{"id":"item_3","type":"command_execution","command":"/bin/zsh -lc 'wc -l < f.txt'","status":"in_progress"}}
{"type":"item.completed","item":{"id":"item_3","type":"command_execution","command":"/bin/zsh -lc 'wc -l < f.txt'","exit_code":0,"status":"completed"}}
{"type":"item.completed","item":{"id":"item_4","type":"agent_message","text":"f.txt contains 3 lines."}}
{"type":"turn.completed","usage":{"input_tokens":33532,"cached_input_tokens":26752,"cache_write_input_tokens":0,"output_tokens":148,"reasoning_output_tokens":22}}`
	p := &codexParser{}
	u := feedUsage(t, p, events)

	if u.InputTokens != 33532-26752 || u.OutputTokens != 148 {
		t.Fatalf("usage = %+v, want input without the cached 26752", u)
	}
	if got := p.response(); got != "f.txt contains 3 lines." {
		t.Fatalf("response = %q", got)
	}
	if tools := feedAll(&codexParser{}, events); len(tools) != 1 || tools[0] != "[tool] command_execution: /bin/zsh -lc 'wc -l < f.txt'" {
		t.Fatalf("tool lines = %q", tools)
	}
}

func TestAntigravityParser_UsageFromStepsAndResult(t *testing.T) {
	steps := `{"event":"step_update","step_update":{"step_index":1,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":7887,"output_tokens":238,"thinking_tokens":146,"cache_read_tokens":0,"total_tokens":8125}}}
{"event":"step_update","step_update":{"step_index":4,"state":"DONE","step_type":"agent_response","text_delta":"done","usage":{"input_tokens":2800,"output_tokens":619,"thinking_tokens":176,"cache_read_tokens":5838,"total_tokens":3419}}}`
	if got, want := feedUsage(t, &antigravityParser{}, steps).TotalTokens, int64(8125+3419); got != want {
		t.Fatalf("streamed TotalTokens = %d, want %d", got, want)
	}

	result := steps + "\n" + `{"event":"result","result":{"status":"SUCCESS","response":"done","usage":{"input_tokens":10687,"output_tokens":857,"thinking_tokens":322,"cache_read_tokens":5838,"total_tokens":11544}}}`
	if got := feedUsage(t, &antigravityParser{}, result).TotalTokens; got != 11544 {
		t.Fatalf("TotalTokens = %d, want agy's own 11544", got)
	}
}

func TestCopilotParser_UsageFromAssistantUsageEvents(t *testing.T) {
	events := `{"type":"assistant.usage","data":{"model":"claude-sonnet-5","apiCallId":"c1","inputTokens":12000,"outputTokens":300,"cacheReadTokens":10000,"cacheWriteTokens":1500,"cost":1}}
{"type":"assistant.usage","data":{"model":"claude-sonnet-5","apiCallId":"c2","inputTokens":13000,"outputTokens":200,"cacheReadTokens":11500,"cacheWriteTokens":1000,"cost":1}}
{"type":"assistant.message","data":{"content":"hello","phase":"final_answer"}}`
	u := feedUsage(t, &copilotParser{}, events)
	if want := int64((12000 - 10000) + (13000 - 11500) + 300 + 200); u.TotalTokens != want {
		t.Fatalf("TotalTokens = %d, want %d: input already contains the cache counts", u.TotalTokens, want)
	}
	if u.Model != "claude-sonnet-5" || u.CostUSD <= 0 {
		t.Fatalf("model %q cost %v, want the model priced from its counts", u.Model, u.CostUSD)
	}
}

func TestUsageMeter_FallsBackToTheRequestedModel(t *testing.T) {
	m := newUsageMeter(0, nil).requesting("gpt-5.6-luna")
	m.final(tokenCount{Input: 1_000_000}, 0, "")
	u := m.usage()
	if u.Model != "gpt-5.6-luna" {
		t.Fatalf("Model = %q, want the requested model when the CLI names none", u.Model)
	}
	if u.CostUSD != 0.20 {
		t.Fatalf("CostUSD = %v, want 1M input at $0.20", u.CostUSD)
	}
}

func TestKnownPrices_MatchesTheMostSpecificModel(t *testing.T) {
	cases := map[string]float64{
		"gpt-6.2-astra":                 8,
		"gpt-6-astra":                   10,
		"gpt-6.1-sol":                   2,
		"gemini-3.1-flash-lite":         0.25,
		"gemini-3-flash-preview":        0.50,
		"gemini-3.1-pro-preview":        2,
		"claude-opus-5-5":               4,
		"models/gemini-4-hydrogen-0612": 1.50,
	}
	for model, input := range cases {
		prices, ok := knownPrices(model)
		if !ok || prices.InputPerMTok != input {
			t.Errorf("knownPrices(%q) = %v, %v; want input $%v", model, prices.InputPerMTok, ok, input)
		}
	}
	if _, ok := knownPrices("gpt-reserve"); ok {
		t.Error("gpt-reserve has no published price and must not be guessed")
	}
}
