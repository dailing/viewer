package agentclaude

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"viewer/internal/agentdriver"
)

// TestDiscoverCatalogViaACP drives the ACP discovery path against the mock
// claude agent: session/new carries configOptions whose select-typed "model"
// option lists bare alias/id values, all grouped into the "default" provider.
func TestDiscoverCatalogViaACP(t *testing.T) {
	mock, err := filepath.Abs("../../../scripts/mock_claude_agent.py")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIEWER_CLAUDE_COMMAND", mock)
	plugin := New()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	catalog, err := plugin.discoverCatalog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Agent != "claude" || len(catalog.Providers) != 1 {
		t.Fatalf("catalog=%#v", catalog)
	}
	if catalog.Providers[0].Provider != "default" {
		t.Fatalf("providers=%#v", catalog.Providers)
	}
	want := []string{"default", "opus", "sonnet", "k3.1-pro[1m]"}
	if len(catalog.Providers[0].Models) != len(want) {
		t.Fatalf("models=%#v", catalog.Providers[0].Models)
	}
	for index, model := range want {
		if catalog.Providers[0].Models[index] != model {
			t.Fatalf("models=%#v", catalog.Providers[0].Models)
		}
	}
}

// TestClaudeModelValue pins the routing-target → bare model encoding used for
// session/set_config_option, and the provider gate that rejects selections the
// adapter can never honor.
func TestClaudeModelValue(t *testing.T) {
	cases := []struct {
		name   string
		target agentdriver.Target
		want   string
	}{
		{"bare model", agentdriver.Target{Provider: "default", Model: "opus"}, "opus"},
		{"empty provider keeps model", agentdriver.Target{Provider: "", Model: "k3.1-pro[1m]"}, "k3.1-pro[1m]"},
		{"empty model", agentdriver.Target{Provider: "default", Model: ""}, ""},
		{"whitespace trimmed", agentdriver.Target{Provider: "default", Model: " sonnet "}, "sonnet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeModelValue(tc.target); got != tc.want {
				t.Fatalf("claudeModelValue(%#v)=%q, want %q", tc.target, got, tc.want)
			}
		})
	}
}

func TestCheckProvider(t *testing.T) {
	for _, provider := range []string{"", "default", " default "} {
		if err := checkProvider(agentdriver.Target{Provider: provider}); err != nil {
			t.Fatalf("checkProvider(%q)=%v", provider, err)
		}
	}
	if err := checkProvider(agentdriver.Target{Provider: "mockzen"}); err == nil {
		t.Fatal("non-default provider must be rejected")
	}
}
