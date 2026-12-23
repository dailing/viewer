package agentclaude_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"viewer/internal/agentdriver"
	"viewer/internal/kernel"
	"viewer/internal/plugins/agentclaude"
	"viewer/internal/plugins/pluginrpc"
	"viewer/sdk/go/busclient"
)

func decode(value, target any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func TestClaudeBusContractWithMockACP(t *testing.T) {
	config := kernel.DefaultConfig()
	config.Host, config.Port = "127.0.0.1", 0
	server := kernel.New(config)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer server.Shutdown(context.Background())
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws", server.Port())

	configClient := busclient.New(url, busclient.Manifest{ID: "agentclaude-test-config", Version: "0.1.0", Slots: map[string]any{"config:_:get": map[string]any{}}, Emits: map[string]any{}})
	if _, err := configClient.Subscribe("config:_:get", func(frame busclient.Frame) {
		_ = pluginrpc.Respond(configClient, frame, agentdriver.Catalog{Agent: "claude", Providers: []agentdriver.ProviderCatalog{{Provider: "configured", Models: []string{"model-a"}}}})
	}); err != nil {
		t.Fatal(err)
	}
	if err := configClient.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer configClient.Close()

	mock, err := filepath.Abs("../../../scripts/mock_claude_agent.py")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIEWER_CLAUDE_COMMAND", mock)
	plugin := agentclaude.New()
	if err := plugin.Start(ctx, url, false); err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()

	caller := busclient.New(url, busclient.Manifest{ID: "agentclaude-test-caller", Version: "0.1.0", Slots: map[string]any{}, Emits: map[string]any{}})
	events := make(chan agentdriver.EventFrame, 16)
	ended := make(chan agentdriver.TurnEndedFrame, 4)
	catalogs := make(chan agentdriver.Catalog, 1)
	_, _ = caller.Subscribe(agentclaude.PluginID+":_:event", func(frame busclient.Frame) {
		var value agentdriver.EventFrame
		if decode(frame.Value, &value) == nil {
			events <- value
		}
	})
	_, _ = caller.Subscribe(agentclaude.PluginID+":_:turn-ended", func(frame busclient.Frame) {
		var value agentdriver.TurnEndedFrame
		if decode(frame.Value, &value) == nil {
			ended <- value
		}
	})
	_, _ = caller.Subscribe(agentclaude.PluginID+":_:catalog", func(frame busclient.Frame) {
		var value agentdriver.Catalog
		if decode(frame.Value, &value) == nil {
			catalogs <- value
		}
	})
	if err := caller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer caller.Close()
	select {
	case catalog := <-catalogs:
		if catalog.Agent != "claude" || len(catalog.Providers) != 1 || catalog.Providers[0].Provider != "configured" || len(catalog.Providers[0].Models) != 1 {
			t.Fatalf("catalog=%#v", catalog)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	startedValue, err := caller.Request(ctx, agentclaude.PluginID+":_:start", map[string]any{"cwd": t.TempDir(), "target": agentdriver.Target{Agent: "claude", Provider: "default", Parameters: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	var started struct {
		SessionID string `json:"session_id"`
	}
	if err := decode(startedValue, &started); err != nil || started.SessionID == "" {
		t.Fatalf("started=%#v err=%v", started, err)
	}
	if _, err := caller.Request(ctx, agentclaude.PluginID+":_:prompt", map[string]any{"session_id": started.SessionID, "turn_id": "turn-1", "text": "hello"}); err != nil {
		t.Fatal(err)
	}
	var commands, thought, text agentdriver.EventFrame
	select {
	case commands = <-events:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case thought = <-events:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case text = <-events:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if commands.TurnID != "turn-1" || commands.Seq != 0 || commands.Kind != "available_commands_update" || commands.Block.Kind != agentdriver.KindOther || !strings.Contains(commands.Block.Payload, `"session_update":"available_commands_update"`) {
		t.Fatalf("commands event=%#v", commands)
	}
	if thought.TurnID != "turn-1" || thought.Seq != 1 || thought.Kind != "agent_thought_chunk" || thought.Block.Kind != agentdriver.KindThinking {
		t.Fatalf("thought event=%#v", thought)
	}
	if text.TurnID != "turn-1" || text.Seq != 2 || text.Block.Kind != agentdriver.KindAgentText || text.Block.Text != "claude: " || text.RawJSON == "" {
		t.Fatalf("text event=%#v", text)
	}
	select {
	case result := <-ended:
		if result.TurnID != "turn-1" || result.StopReason != "end_turn" {
			t.Fatalf("ended=%#v", result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	if _, err := caller.Request(ctx, agentclaude.PluginID+":_:prompt", map[string]any{"session_id": started.SessionID, "turn_id": "turn-2", "text": "long"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-events:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancelled, err := caller.Request(ctx, agentclaude.PluginID+":_:cancel", map[string]any{"session_id": started.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	var stopped struct {
		Stopped bool `json:"stopped"`
	}
	_ = decode(cancelled, &stopped)
	if !stopped.Stopped {
		t.Fatalf("cancel=%#v", cancelled)
	}
	select {
	case result := <-ended:
		if result.TurnID != "turn-2" || result.StopReason != "cancelled" {
			t.Fatalf("ended=%#v", result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// TestClaudeStartEnforcesModel covers the routing-profile model enforcement:
// a valid bare model value is applied via session/set_config_option, a bogus
// value fails the start with the adapter's server-side validation error, and
// a non-default provider is rejected before any subprocess is spawned.
func TestClaudeStartEnforcesModel(t *testing.T) {
	config := kernel.DefaultConfig()
	config.Host, config.Port = "127.0.0.1", 0
	server := kernel.New(config)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	defer server.Shutdown(context.Background())
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws", server.Port())

	configClient := busclient.New(url, busclient.Manifest{ID: "agentclaude-model-test-config", Version: "0.1.0", Slots: map[string]any{"config:_:get": map[string]any{}}, Emits: map[string]any{}})
	if _, err := configClient.Subscribe("config:_:get", func(frame busclient.Frame) { _ = pluginrpc.Respond(configClient, frame, nil) }); err != nil {
		t.Fatal(err)
	}
	if err := configClient.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer configClient.Close()

	mock, err := filepath.Abs("../../../scripts/mock_claude_agent.py")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("VIEWER_CLAUDE_COMMAND", mock)
	plugin := agentclaude.New()
	if err := plugin.Start(ctx, url, false); err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()

	caller := busclient.New(url, busclient.Manifest{ID: "agentclaude-model-test-caller", Version: "0.1.0", Slots: map[string]any{}, Emits: map[string]any{}})
	if err := caller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer caller.Close()

	startedValue, err := caller.Request(ctx, agentclaude.PluginID+":_:start", map[string]any{"cwd": t.TempDir(), "target": agentdriver.Target{Agent: "claude", Provider: "default", Model: "opus", Parameters: map[string]any{}}})
	if err != nil {
		t.Fatalf("valid model selection must start: %v", err)
	}
	var started struct {
		SessionID string `json:"session_id"`
	}
	if err := decode(startedValue, &started); err != nil || started.SessionID == "" {
		t.Fatalf("started=%#v err=%v", started, err)
	}

	_, err = caller.Request(ctx, agentclaude.PluginID+":_:start", map[string]any{"cwd": t.TempDir(), "target": agentdriver.Target{Agent: "claude", Provider: "default", Model: "no-such-model", Parameters: map[string]any{}}})
	if err == nil || !strings.Contains(err.Error(), "model not found") {
		t.Fatalf("bogus model must fail the start with the agent validation error: err=%v", err)
	}

	_, err = caller.Request(ctx, agentclaude.PluginID+":_:start", map[string]any{"cwd": t.TempDir(), "target": agentdriver.Target{Agent: "claude", Provider: "mockzen", Model: "model-a", Parameters: map[string]any{}}})
	if err == nil || !strings.Contains(err.Error(), "unsupported provider") {
		t.Fatalf("non-default provider must be rejected before start: err=%v", err)
	}
}
