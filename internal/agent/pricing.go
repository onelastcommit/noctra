package agent

import "strings"

type ModelPrices struct {
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheWritePerMTok float64
	CacheReadPerMTok  float64
}

type modelPriceEntry struct {
	match  string
	prices ModelPrices
}

var modelPriceTable = []modelPriceEntry{
	{"fable-5-2", ModelPrices{InputPerMTok: 8, OutputPerMTok: 40, CacheWritePerMTok: 10, CacheReadPerMTok: 0.20}},
	{"mythos-5-2", ModelPrices{InputPerMTok: 8, OutputPerMTok: 40, CacheWritePerMTok: 10, CacheReadPerMTok: 0.20}},
	{"fable", ModelPrices{InputPerMTok: 10, OutputPerMTok: 50, CacheWritePerMTok: 12.50, CacheReadPerMTok: 0.25}},
	{"mythos", ModelPrices{InputPerMTok: 10, OutputPerMTok: 50, CacheWritePerMTok: 12.50, CacheReadPerMTok: 0.25}},
	{"opus-5-5", ModelPrices{InputPerMTok: 4, OutputPerMTok: 20, CacheWritePerMTok: 5, CacheReadPerMTok: 0.20}},
	{"opus", ModelPrices{InputPerMTok: 5, OutputPerMTok: 25, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50}},
	{"sonnet-5-5", ModelPrices{InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.10}},
	{"sonnet-5", ModelPrices{InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.20}},
	{"sonnet", ModelPrices{InputPerMTok: 3, OutputPerMTok: 15, CacheWritePerMTok: 3.75, CacheReadPerMTok: 0.30}},
	{"haiku-5-5", ModelPrices{InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheWritePerMTok: 0.125, CacheReadPerMTok: 0.01}},
	{"haiku", ModelPrices{InputPerMTok: 1, OutputPerMTok: 5, CacheWritePerMTok: 1.25, CacheReadPerMTok: 0.10}},
	{"gpt-6.3-astra", ModelPrices{InputPerMTok: 8, OutputPerMTok: 40, CacheWritePerMTok: 10, CacheReadPerMTok: 0.40}},
	{"gpt-6.2-astra", ModelPrices{InputPerMTok: 8, OutputPerMTok: 40, CacheWritePerMTok: 10, CacheReadPerMTok: 0.40}},
	{"gpt-6.2-sol", ModelPrices{InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.10}},
	{"gpt-6.1-sol", ModelPrices{InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.10}},
	{"gpt-6.1-terra", ModelPrices{InputPerMTok: 1, OutputPerMTok: 5, CacheWritePerMTok: 1.25, CacheReadPerMTok: 0.05}},
	{"gpt-6-astra", ModelPrices{InputPerMTok: 10, OutputPerMTok: 50, CacheWritePerMTok: 12.50, CacheReadPerMTok: 1}},
	{"gpt-6-sol", ModelPrices{InputPerMTok: 2, OutputPerMTok: 10, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.20}},
	{"gpt-6-luna", ModelPrices{InputPerMTok: 0.10, OutputPerMTok: 0.50, CacheWritePerMTok: 0.125, CacheReadPerMTok: 0.01}},
	{"gpt-5.6-sol", ModelPrices{InputPerMTok: 5, OutputPerMTok: 30, CacheWritePerMTok: 6.25, CacheReadPerMTok: 0.50}},
	{"gpt-5.6-terra", ModelPrices{InputPerMTok: 2, OutputPerMTok: 12, CacheWritePerMTok: 2.50, CacheReadPerMTok: 0.20}},
	{"gpt-5.6-luna", ModelPrices{InputPerMTok: 0.20, OutputPerMTok: 1.20, CacheWritePerMTok: 0.25, CacheReadPerMTok: 0.02}},
	{"gemini-4-carbon", ModelPrices{InputPerMTok: 4, OutputPerMTok: 20, CacheWritePerMTok: 4, CacheReadPerMTok: 0.20}},
	{"gemini-4-argon", ModelPrices{InputPerMTok: 4, OutputPerMTok: 20, CacheWritePerMTok: 4, CacheReadPerMTok: 0.20}},
	{"gemini-4-neon", ModelPrices{InputPerMTok: 3, OutputPerMTok: 15, CacheWritePerMTok: 3, CacheReadPerMTok: 0.15}},
	{"gemini-4-hydrogen", ModelPrices{InputPerMTok: 1.50, OutputPerMTok: 7.50, CacheWritePerMTok: 1.50, CacheReadPerMTok: 0.075}},
	{"gemini-3.8-flash", ModelPrices{InputPerMTok: 0.75, OutputPerMTok: 3.75, CacheWritePerMTok: 0.75, CacheReadPerMTok: 0.075}},
	{"gemini-3.6-flash", ModelPrices{InputPerMTok: 0.75, OutputPerMTok: 3.75, CacheWritePerMTok: 0.75, CacheReadPerMTok: 0.075}},
	{"gemini-3.5-flash-lite", ModelPrices{InputPerMTok: 0.30, OutputPerMTok: 2.50, CacheWritePerMTok: 0.30, CacheReadPerMTok: 0.03}},
	{"gemini-3.1-flash-lite", ModelPrices{InputPerMTok: 0.25, OutputPerMTok: 1.50, CacheWritePerMTok: 0.25, CacheReadPerMTok: 0.025}},
	{"gemini-3.1-pro", ModelPrices{InputPerMTok: 2, OutputPerMTok: 12, CacheWritePerMTok: 2, CacheReadPerMTok: 0.20}},
	{"gemini-3-flash", ModelPrices{InputPerMTok: 0.50, OutputPerMTok: 3, CacheWritePerMTok: 0.50, CacheReadPerMTok: 0.05}},
	{"gemini-2.5-flash-lite", ModelPrices{InputPerMTok: 0.10, OutputPerMTok: 0.40, CacheWritePerMTok: 0.10, CacheReadPerMTok: 0.01}},
}

var fallbackModelPrices = ModelPrices{InputPerMTok: 3, OutputPerMTok: 15, CacheWritePerMTok: 3.75, CacheReadPerMTok: 0.30}

func PricesForModel(model string) ModelPrices {
	if prices, ok := knownPrices(model); ok {
		return prices
	}
	return fallbackModelPrices
}

func knownPrices(model string) (ModelPrices, bool) {
	lowered := strings.ToLower(model)
	if lowered == "" {
		return ModelPrices{}, false
	}
	for _, entry := range modelPriceTable {
		if strings.Contains(lowered, entry.match) {
			return entry.prices, true
		}
	}
	return ModelPrices{}, false
}

func (p ModelPrices) Estimate(inputTokens, outputTokens, cacheWriteTokens, cacheReadTokens int64) float64 {
	return float64(inputTokens)/1e6*p.InputPerMTok +
		float64(outputTokens)/1e6*p.OutputPerMTok +
		float64(cacheWriteTokens)/1e6*p.CacheWritePerMTok +
		float64(cacheReadTokens)/1e6*p.CacheReadPerMTok
}
