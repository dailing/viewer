package acp

import "testing"

func TestParseTokenUsageRequiresActualUsage(t *testing.T) {
	if usage := ParseTokenUsage("usage_update", map[string]any{"used": 13942.0, "size": 258400.0}); usage != nil {
		t.Fatalf("context fill must not become consumption: %#v", usage)
	}
	usage := ParseTokenUsage("usage_update", map[string]any{"usage": map[string]any{"prompt_tokens": 100.0, "completion_tokens": 20.0, "cached_tokens": 60.0}})
	if usage == nil || usage.InputTokens == nil || *usage.InputTokens != 100 || usage.TotalTokens == nil || *usage.TotalTokens != 120 || usage.CachedInputTokens == nil || *usage.CachedInputTokens != 60 {
		t.Fatalf("usage=%#v", usage)
	}
}

func TestParsePromptUsageAliasesKeepsCacheAndThoughtSubsets(t *testing.T) {
	usage := ParseTokenUsage("usage_update", map[string]any{"inputTokens": 100.0, "outputTokens": 20.0, "totalTokens": 120.0, "cachedReadTokens": 40.0, "cachedWriteTokens": 10.0, "thoughtTokens": 5.0})
	if usage == nil || *usage.TotalTokens != 120 || *usage.InputTokens != 100 || *usage.CachedInputTokens != 40 || *usage.CacheWriteInputTokens != 10 || *usage.ReasoningOutputTokens != 5 {
		t.Fatalf("prompt usage = %#v", usage)
	}
}
