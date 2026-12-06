package agentcodex_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"viewer/internal/agentdriver"
	"viewer/internal/kernel"
	"viewer/internal/plugins/agentcodex"
	"viewer/internal/plugins/pluginrpc"
	"viewer/internal/usage"
	"viewer/sdk/go/busclient"
)

func decode(value, target any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

func TestCodexBusContractWithMockServer(t *testing.T) {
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

	configClient := busclient.New(url, busclient.Manifest{ID: "agentcodex-test-config", Version: "0.1.0", Slots: map[string]any{"config:_:get": map[string]any{}}, Emits: map[string]any{}})
	_, _ = configClient.Subscribe("config:_:get", func(frame busclient.Frame) { _ = pluginrpc.Respond(configClient, frame, nil) })
	if err := configClient.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer configClient.Close()

	_, file, _, _ := runtime.Caller(0)
	mock := filepath.Join(filepath.Dir(file), "..", "..", "..", "scripts", "mock_codex_server.py")
	usageCount := filepath.Join(t.TempDir(), "usage-count")
	t.Setenv("MOCK_CODEX_USAGE_COUNT", usageCount)
	t.Setenv("VIEWER_CODEX_APP_SERVER_COMMAND", mock)
	plugin := agentcodex.New()
	if err := plugin.Start(ctx, url, false); err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()

	caller := busclient.New(url, busclient.Manifest{ID: "agentcodex-test-caller", Version: "0.1.0", Slots: map[string]any{}, Emits: map[string]any{}})
	events := make(chan agentdriver.EventFrame, 16)
	ended := make(chan agentdriver.TurnEndedFrame, 4)
	catalogs := make(chan agentdriver.Catalog, 1)
	_, _ = caller.Subscribe(agentcodex.PluginID+":_:event", func(frame busclient.Frame) {
		var value agentdriver.EventFrame
		if decode(frame.Value, &value) == nil {
			events <- value
		}
	})
	_, _ = caller.Subscribe(agentcodex.PluginID+":_:turn-ended", func(frame busclient.Frame) {
		var value agentdriver.TurnEndedFrame
		if decode(frame.Value, &value) == nil {
			ended <- value
		}
	})
	_, _ = caller.Subscribe(agentcodex.PluginID+":_:catalog", func(frame busclient.Frame) {
		var value agentdriver.Catalog
		if decode(frame.Value, &value) == nil {
			catalogs <- value
		}
	})
	if err := caller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer caller.Close()
	// The boot fallback catalog (empty models) may arrive first; wait for the
	// background discovery refresh to republish the catalog with models.
	catalogOK := false
	for !catalogOK {
		select {
		case catalog := <-catalogs:
			catalogOK = catalog.Agent == "codex" && len(catalog.Providers) == 1 && len(catalog.Providers[0].Models) == 2
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}

	usageValue, err := caller.Request(ctx, agentcodex.PluginID+":_:usage", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var quota usage.Account
	if err := decode(usageValue, &quota); err != nil || quota.Plan != "plus" || len(quota.Windows) != 2 || quota.Windows[1].ID != "7d" || quota.Windows[1].UsedPercent != 25 {
		t.Fatalf("usage=%#v err=%v", quota, err)
	}
	// A legacy force flag must not bypass the one-minute upstream rate limit.
	usageValue, err = caller.Request(ctx, agentcodex.PluginID+":_:usage", map[string]any{"force": true})
	if err != nil {
		t.Fatal(err)
	}
	var cachedQuota usage.Account
	if err := decode(usageValue, &cachedQuota); err != nil || cachedQuota.FetchedAt != quota.FetchedAt || len(cachedQuota.Windows) != 2 || cachedQuota.Windows[0].UsedPercent != 5 {
		t.Fatalf("cached usage=%#v err=%v", cachedQuota, err)
	}
	if data, err := os.ReadFile(usageCount); err != nil || string(data) != "1" {
		t.Fatalf("upstream usage calls=%q err=%v, want 1", data, err)
	}

	startedValue, err := caller.Request(ctx, agentcodex.PluginID+":_:start", map[string]any{"cwd": t.TempDir(), "target": agentdriver.Target{Agent: "codex-app-server", Provider: "openai-subscription", Model: "gpt-test", Parameters: map[string]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	var started struct {
		SessionID string `json:"session_id"`
	}
	if err := decode(startedValue, &started); err != nil || started.SessionID == "" {
		t.Fatalf("started=%#v err=%v", started, err)
	}
	if _, err := caller.Request(ctx, agentcodex.PluginID+":_:prompt", map[string]any{"session_id": started.SessionID, "turn_id": "turn-1", "text": "hello"}); err != nil {
		t.Fatal(err)
	}
	foundText := false
	for !foundText {
		select {
		case event := <-events:
			if event.SessionID != started.SessionID || event.TurnID != "turn-1" || event.RawJSON == "" || event.Block.Kind == "" {
				t.Fatalf("event=%#v", event)
			}
			foundText = event.Block.Kind == agentdriver.KindAgentText && event.Block.Text == "mock answer"
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	select {
	case result := <-ended:
		if result.TurnID != "turn-1" || result.StopReason != "end_turn" {
			t.Fatalf("ended=%#v", result)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestCodexUsageFailureRemainsVisibleAsAccountError(t *testing.T) {
	config := kernel.DefaultConfig()
	config.Host, config.Port = "127.0.0.1", 0
	server := kernel.New(config)
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	url := fmt.Sprintf("ws://127.0.0.1:%d/ws", server.Port())

	_, file, _, _ := runtime.Caller(0)
	mock := filepath.Join(filepath.Dir(file), "..", "..", "..", "scripts", "mock_codex_server.py")
	t.Setenv("VIEWER_CODEX_APP_SERVER_COMMAND", mock)
	t.Setenv("MOCK_CODEX_USAGE_ERROR", "rate limits temporarily unavailable")
	plugin := agentcodex.New()
	if err := plugin.Start(ctx, url, false); err != nil {
		t.Fatal(err)
	}
	defer plugin.Close()
	caller := busclient.New(url, busclient.Manifest{ID: "agentcodex-usage-error-test", Version: "0.1.0", Slots: map[string]any{}, Emits: map[string]any{}})
	if err := caller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer caller.Close()

	value, err := caller.Request(ctx, agentcodex.PluginID+":_:usage", map[string]any{})
	if err != nil {
		t.Fatalf("provider failures must use the per-account error field: %v", err)
	}
	var account usage.Account
	if err := decode(value, &account); err != nil {
		t.Fatal(err)
	}
	if account.ID != "codex" || account.Name != "Codex GPT" || !strings.Contains(account.Error, "temporarily unavailable") || len(account.Windows) != 0 {
		t.Fatalf("account = %#v", account)
	}
}
