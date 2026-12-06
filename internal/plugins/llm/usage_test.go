package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"viewer/internal/kernel"
	"viewer/internal/plugins/pluginrpc"
	"viewer/sdk/go/busclient"
)

func TestFetchKimiUsagePrefersCountersAndHandlesMissingRemaining(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/coding/v1/usages" {
			t.Errorf("path = %q", request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("missing bearer credential")
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"usage": map[string]any{"limit": "100", "used": "100", "resetTime": "2026-11-22T07:08:22.016154Z"},
			"limits": []any{map[string]any{
				"window": map[string]any{"duration": 300, "timeUnit": "TIME_UNIT_MINUTE"},
				"detail": map[string]any{"limit": "100", "used": "12", "remaining": "88", "resetTime": "2026-11-16T19:08:22.016154Z"},
			}},
			// Deliberately contradictory: live counter fields are authoritative.
			"usages": map[string]any{
				"limit_5h": map[string]any{"used_ratio": 0, "reset_time": "2026-11-16T19:08:22Z"},
				"limit_7d": map[string]any{"used_ratio": 0, "reset_time": "2026-11-22T07:08:22Z"},
			},
		})
	}))
	defer server.Close()
	windows, err := fetchKimiUsage(context.Background(), server.Client(), server.URL+"/coding/v1", "test-key")
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || windows[0].ID != "5h" || windows[1].ID != "7d" {
		t.Fatalf("windows = %#v", windows)
	}
	if windows[0].UsedPercent != 12 || windows[0].WindowSeconds != shortWindowSeconds || windows[0].ResetAt != "2026-11-16T19:08:22Z" {
		t.Errorf("5h window = %#v", windows[0])
	}
	if windows[1].UsedPercent != 100 || windows[1].WindowSeconds != weekWindowSeconds || windows[1].ResetAt != "2026-11-22T07:08:22Z" {
		t.Errorf("7d window = %#v", windows[1])
	}
}

func TestFetchKimiUsageRatioFallback(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"usages":{"limit_5h":{"used_ratio":0.1243,"reset_time":"2026-11-16T19:08:22Z"},"limit_7d":{"used_ratio":0.1201,"reset_time":"2026-11-22T07:08:22Z"}}}`))
	}))
	defer server.Close()
	windows, err := fetchKimiUsage(context.Background(), server.Client(), server.URL+"/coding/v1", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(windows) != 2 || windows[0].UsedPercent != 12.43 || windows[1].UsedPercent != 12.01 {
		t.Fatalf("ratio windows = %#v", windows)
	}
}

func TestKimiUsageAccountsFiltersProvidersAndSupportsActiveOnly(t *testing.T) {
	active := Config{Endpoint: "https://api.kimi.com/coding/v1", APIKey: "a", Model: "k2.8"}
	profiles := []storedProfile{
		{ID: "deepseek", Endpoint: "https://api.deepseek.com/v1", Model: "deepseek"},
		{ID: "kimi-dl", Name: "Kimi DL", Endpoint: active.Endpoint, APIKey: "a", Model: "k2.8"},
	}
	activeID, accounts, targets := kimiUsageAccounts(active, profiles)
	if activeID != "kimi-dl" || len(accounts) != 1 || len(targets) != 1 || !accounts[0].Active {
		t.Fatalf("activeID=%q accounts=%#v targets=%#v", activeID, accounts, targets)
	}
	activeID, accounts, targets = kimiUsageAccounts(active, nil)
	if activeID != "active" || len(accounts) != 1 || len(targets) != 1 || targets[0].APIKey != "a" {
		t.Fatalf("active-only activeID=%q accounts=%#v targets=%#v", activeID, accounts, targets)
	}
}

func TestUsageRPCCachesEveryRequestForOneMinute(t *testing.T) {
	var upstreamCalls int32
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		atomic.AddInt32(&upstreamCalls, 1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"usages":{"limit_7d":{"used_ratio":0.25}}}`))
	}))
	defer upstream.Close()

	kernelConfig := kernel.DefaultConfig()
	kernelConfig.Host, kernelConfig.Port = "127.0.0.1", 0
	kernelServer := kernel.New(kernelConfig)
	if err := kernelServer.Start(); err != nil {
		t.Fatal(err)
	}
	defer kernelServer.Shutdown(context.Background())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	kernelWS := fmt.Sprintf("ws://127.0.0.1:%d/ws", kernelServer.Port())

	configClient := busclient.New(kernelWS, busclient.Manifest{ID: "llm-usage-test-config", Version: "0.1.0", Slots: map[string]any{"config:_:get": map[string]any{}}, Emits: map[string]any{}})
	_, _ = configClient.Subscribe("config:_:get", func(frame busclient.Frame) {
		request, _ := pluginrpc.Object(frame)
		switch request["key"] {
		case "active":
			_ = pluginrpc.Respond(configClient, frame, Config{Endpoint: upstream.URL + "/coding/v1", Model: "k2.8"})
		case "profiles":
			_ = pluginrpc.Respond(configClient, frame, []storedProfile{})
		default:
			_ = pluginrpc.Respond(configClient, frame, nil)
		}
	})
	if err := configClient.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer configClient.Close()

	plugin := New()
	if err := plugin.Start(ctx, kernelWS, false); err != nil {
		t.Fatal(err)
	}
	defer plugin.Close(context.Background())
	caller := busclient.New(kernelWS, busclient.Manifest{ID: "llm-usage-test-caller", Version: "0.1.0", Slots: map[string]any{}, Emits: map[string]any{}})
	if err := caller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer caller.Close()

	first, err := caller.Request(ctx, "llm:_:usage", map[string]any{}, rpcBudget)
	if err != nil {
		t.Fatal(err)
	}
	second, err := caller.Request(ctx, "llm:_:usage", map[string]any{"force": true}, rpcBudget)
	if err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&upstreamCalls) != 1 {
		t.Fatalf("upstream calls = %d, want 1", upstreamCalls)
	}
	firstJSON, _ := json.Marshal(first)
	secondJSON, _ := json.Marshal(second)
	if string(firstJSON) != string(secondJSON) {
		t.Fatalf("cached reply differs:\nfirst=%s\nsecond=%s", firstJSON, secondJSON)
	}
}
