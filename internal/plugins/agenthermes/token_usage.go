package agenthermes

import (
	"context"
	"encoding/json"

	"viewer/internal/agentdriver"
)

// Hermes returns cumulative counters from the AIAgent process in session/prompt.
// Each Viewer session owns one fresh process, including when loading history.
// Keep the baseline with that process, never with the role/provider configuration.
func usageDelta(previous, current *agentdriver.TokenUsage) *agentdriver.TokenUsage {
	if current == nil {
		return nil
	}
	first := previous == nil
	if first {
		previous = &agentdriver.TokenUsage{}
	}
	// A decrease means counters restarted. Rebase the entire snapshot; mixing
	// positive fields from one generation with a reset total invents usage.
	for _, pair := range [][2]*int64{{previous.InputTokens, current.InputTokens}, {previous.OutputTokens, current.OutputTokens}, {previous.TotalTokens, current.TotalTokens}} {
		if pair[0] != nil && pair[1] != nil && *pair[1] < *pair[0] {
			return nil
		}
	}
	delta := func(before, after *int64) *int64 {
		if after == nil {
			return nil
		}
		if before == nil {
			if first {
				return agentdriver.Int64(*after)
			}
			return nil // A newly exposed field has no known prior baseline.
		}
		if *after < *before {
			return nil
		}
		return agentdriver.Int64(*after - *before)
	}
	return (&agentdriver.TokenUsage{
		InputTokens:           delta(previous.InputTokens, current.InputTokens),
		CachedInputTokens:     delta(previous.CachedInputTokens, current.CachedInputTokens),
		CacheWriteInputTokens: delta(previous.CacheWriteInputTokens, current.CacheWriteInputTokens),
		OutputTokens:          delta(previous.OutputTokens, current.OutputTokens),
		ReasoningOutputTokens: delta(previous.ReasoningOutputTokens, current.ReasoningOutputTokens),
		TotalTokens:           delta(previous.TotalTokens, current.TotalTokens),
	}).Finalize()
}

func (p *Plugin) publishPromptUsage(sessionID string, current *session, totals *agentdriver.TokenUsage) {
	p.mu.Lock()
	// Missing a cumulative snapshot breaks Turn attribution. Re-establish the
	// baseline on the next report instead of charging multiple Turns to it.
	if totals == nil {
		current.usageGap = true
		p.mu.Unlock()
		return
	}
	if current.usageGap {
		current.usageTotals = totals
		current.usageGap = false
		p.mu.Unlock()
		return
	}
	usage := usageDelta(current.usageTotals, totals)
	if totals != nil {
		current.usageTotals = totals
	}
	// A future Hermes that sends real per-response usage must not be counted twice.
	if usage == nil || current.sawUsage {
		p.mu.Unlock()
		return
	}
	seq, turnID := current.seq, current.turnID
	current.seq++
	p.mu.Unlock()
	raw, _ := json.Marshal(map[string]any{"usage": usage, "source": "session/prompt", "scope": "turn_delta"})
	_ = p.client.Publish(context.Background(), PluginID+":_:event", agentdriver.EventFrame{
		SessionID: sessionID, TurnID: turnID, Seq: seq, Kind: "prompt_usage",
		RawJSON: string(raw), Block: agentdriver.Block{Kind: agentdriver.KindOther}, Usage: usage,
	})
}
