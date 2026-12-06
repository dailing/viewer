package agenthermes

import (
	"testing"
	"viewer/internal/agentdriver"
)

func TestUsageDeltaDoesNotRecountHistoryOrInventMissingFields(t *testing.T) {
	first := &agentdriver.TokenUsage{InputTokens: agentdriver.Int64(100), OutputTokens: agentdriver.Int64(20), TotalTokens: agentdriver.Int64(120)}
	next := &agentdriver.TokenUsage{InputTokens: agentdriver.Int64(150), OutputTokens: agentdriver.Int64(30), TotalTokens: agentdriver.Int64(180)}
	delta := usageDelta(first, next)
	if *delta.TotalTokens != 60 || *delta.InputTokens != 50 || delta.CachedInputTokens != nil {
		t.Fatalf("delta = %#v", delta)
	}
	if usageDelta(first, nil) != nil {
		t.Fatal("missing usage was invented")
	}
	if usageDelta(next, first) != nil {
		t.Fatal("counter rollback was counted as consumption")
	}
	if *usageDelta(nil, first).TotalTokens != 120 {
		t.Fatal("new process lost first usage")
	}
	next.CachedInputTokens = agentdriver.Int64(70)
	if usageDelta(first, next).CachedInputTokens != nil {
		t.Fatal("new optional field included historical cached tokens")
	}
	reset := &agentdriver.TokenUsage{InputTokens: agentdriver.Int64(10), OutputTokens: agentdriver.Int64(30), TotalTokens: agentdriver.Int64(40)}
	if usageDelta(first, reset) != nil {
		t.Fatal("mixed-generation counters were counted")
	}

}

func TestMissingPromptUsageRebasesWithoutChargingAnotherTurn(t *testing.T) {
	plugin := &Plugin{}
	current := &session{usageTotals: &agentdriver.TokenUsage{TotalTokens: agentdriver.Int64(120)}}
	plugin.publishPromptUsage("session", current, nil)
	if !current.usageGap {
		t.Fatal("missing cumulative snapshot did not break attribution")
	}
	totals := &agentdriver.TokenUsage{TotalTokens: agentdriver.Int64(500)}
	// No bus client is needed: the recovery snapshot must not publish consumption.
	plugin.publishPromptUsage("session", current, totals)
	if current.usageGap || current.usageTotals != totals {
		t.Fatal("baseline did not recover")
	}
	delta := usageDelta(current.usageTotals, &agentdriver.TokenUsage{TotalTokens: agentdriver.Int64(560)})
	if *delta.TotalTokens != 60 {
		t.Fatal("historical usage was charged again")
	}
}
