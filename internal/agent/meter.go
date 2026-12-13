package agent

import (
	"context"
	"fmt"
)

type tokenCount struct {
	Input      int64
	CacheWrite int64
	CacheRead  int64
	Output     int64
}

func (t tokenCount) freshInput() int64 {
	return t.Input + t.CacheWrite
}

func (t tokenCount) counted() int64 {
	return t.freshInput() + t.Output
}

func (t tokenCount) isZero() bool {
	return t == tokenCount{}
}

func (t tokenCount) plus(o tokenCount) tokenCount {
	return tokenCount{
		Input:      t.Input + o.Input,
		CacheWrite: t.CacheWrite + o.CacheWrite,
		CacheRead:  t.CacheRead + o.CacheRead,
		Output:     t.Output + o.Output,
	}
}

func (t tokenCount) minus(o tokenCount) tokenCount {
	return tokenCount{
		Input:      t.Input - o.Input,
		CacheWrite: t.CacheWrite - o.CacheWrite,
		CacheRead:  t.CacheRead - o.CacheRead,
		Output:     t.Output - o.Output,
	}
}

func (t tokenCount) estimateCost(model string) float64 {
	prices, ok := knownPrices(model)
	if !ok {
		return 0
	}
	return prices.Estimate(t.Input, t.Output, t.CacheWrite, t.CacheRead)
}

type usageMeter struct {
	limit   int64
	onLimit context.CancelFunc
	tripped bool

	streamed tokenCount
	byCall   map[string]tokenCount
	models   map[string]modelShare
	lastSeen string

	reported      tokenCount
	haveReported  bool
	reportedCost  float64
	reportedModel string

	requestedModel string
}

func newUsageMeter(limit int64, onLimit context.CancelFunc) *usageMeter {
	return &usageMeter{limit: limit, onLimit: onLimit}
}

func (m *usageMeter) requesting(model string) *usageMeter {
	m.requestedModel = model
	return m
}

func (m *usageMeter) call(id, model string, t tokenCount) {
	delta := t
	if id != "" {
		if m.byCall == nil {
			m.byCall = map[string]tokenCount{}
		}
		delta = t.minus(m.byCall[id])
		m.byCall[id] = t
	}
	m.streamed = m.streamed.plus(delta)
	if model != "" {
		if m.models == nil {
			m.models = map[string]modelShare{}
		}
		share := m.models[model]
		share.OutputTokens += delta.Output
		m.models[model] = share
		m.lastSeen = model
	}
	if !m.tripped && m.limit > 0 && m.streamed.counted() >= m.limit {
		m.tripped = true
		if m.onLimit != nil {
			m.onLimit()
		}
	}
}

func (m *usageMeter) final(t tokenCount, costUSD float64, model string) {
	m.reported, m.haveReported = t, true
	m.reportedCost = costUSD
	if model != "" {
		m.reportedModel = model
	}
}

func (m *usageMeter) model() string {
	if m.reportedModel != "" {
		return m.reportedModel
	}
	if p := primaryModel(m.models); p != "" {
		return p
	}
	if m.lastSeen != "" {
		return m.lastSeen
	}
	return m.requestedModel
}

func (m *usageMeter) usage() Usage {
	counts := m.streamed
	if m.haveReported && !m.reported.isZero() {
		counts = m.reported
	}
	model := m.model()
	cost := m.reportedCost
	if cost == 0 {
		cost = counts.estimateCost(model)
	}
	return Usage{
		InputTokens:  counts.freshInput(),
		OutputTokens: counts.Output,
		TotalTokens:  counts.counted(),
		CostUSD:      cost,
		Model:        model,
	}
}

func (m *usageMeter) capNote() string {
	if !m.tripped {
		return ""
	}
	return fmt.Sprintf("[noctra] run aborted: per-run token ceiling %d reached (cumulative ~%d)", m.limit, m.streamed.counted())
}

func (m *usageMeter) capErr() error {
	return fmt.Errorf("%w: cumulative ~%d tokens (ceiling %d)", ErrTokenCapExceeded, m.streamed.counted(), m.limit)
}
