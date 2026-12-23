package supervisor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"viewer/sdk/go/busclient"
)

// makeRescuePluginDir creates a plugin package whose backend/run sleeps as
// the service process and handles --rescue as the one-shot cleanup command.
func makeRescuePluginDir(t *testing.T, pluginJSON string) (dir string, marker string) {
	t.Helper()
	marker = filepath.Join(t.TempDir(), "rescue-ran")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"${1:-}\" = \"--rescue\" ]; then echo rescue-output; touch %s; exit 0; fi\nsleep 30\n", marker)
	dir = makePluginDir(t, script)
	if pluginJSON != "" {
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(pluginJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, marker
}

func TestRescueCommandLifecycle(t *testing.T) {
	registryPath := filepath.Join(t.TempDir(), "registry.json")
	caller := startTestManager(t, registryPath)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pluginJSON := `{"id":"rescuable","rescue":{"label":"清理虚拟机","hint":"后端不在运行","command":["backend/run","--rescue"]}}`
	dir, marker := makeRescuePluginDir(t, pluginJSON)
	if _, err := caller.Request(ctx, "supervisor:_:upsert", map[string]any{"id": "rescuable", "path": dir}, 5*time.Second); err != nil {
		t.Fatal(err)
	}

	// The list payload carries the plugin.json rescue block.
	entry := listEntry(t, caller, "rescuable")
	rescue, _ := entry["rescue"].(map[string]any)
	if rescue == nil || rescue["label"] != "清理虚拟机" || rescue["hint"] != "后端不在运行" {
		t.Fatalf("list payload missing rescue block: %#v", entry)
	}
	command, _ := rescue["command"].([]any)
	if len(command) != 2 || command[0] != "backend/run" || command[1] != "--rescue" {
		t.Fatalf("unexpected rescue command: %#v", rescue["command"])
	}

	// Rescue runs the declared argv without the launch ABI's --kernel-ws.
	reply, err := caller.Request(ctx, "supervisor:_:rescue", map[string]any{"id": "rescuable"}, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	result := reply.(map[string]any)
	if code, _ := result["exit_code"].(float64); code != 0 {
		t.Fatalf("rescue exit code: %#v output=%v", result["exit_code"], result["output"])
	}
	if output, _ := result["output"].(string); !strings.Contains(output, "rescue-output") {
		t.Fatalf("rescue output missing: %#v", result["output"])
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("rescue command did not run: %v", err)
	}
}

func TestRescueRefusedWhileRunning(t *testing.T) {
	registryPath := filepath.Join(t.TempDir(), "registry.json")
	caller := startTestManager(t, registryPath)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pluginJSON := `{"id":"running-rescue","rescue":{"command":["backend/run","--rescue"]}}`
	dir, marker := makeRescuePluginDir(t, pluginJSON)
	if _, err := caller.Request(ctx, "supervisor:_:upsert", map[string]any{"id": "running-rescue", "path": dir}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := caller.Request(ctx, "supervisor:_:start", map[string]any{"id": "running-rescue"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	waitForState(t, caller, "running-rescue", "starting")

	_, err := caller.Request(ctx, "supervisor:_:rescue", map[string]any{"id": "running-rescue"}, 5*time.Second)
	var rpcErr *busclient.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "plugin_running" {
		t.Fatalf("rescue on a running plugin must fail with plugin_running, got %v", err)
	}
	if _, statErr := os.Stat(marker); statErr == nil {
		t.Fatal("rescue command ran while the plugin was running")
	}
	if _, err := caller.Request(ctx, "supervisor:_:stop", map[string]any{"id": "running-rescue"}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	waitForState(t, caller, "running-rescue", "stopped")

	// After the plugin stops, the same rescue command becomes available.
	if _, err := caller.Request(ctx, "supervisor:_:rescue", map[string]any{"id": "running-rescue"}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("rescue command did not run after stop: %v", err)
	}
}

func TestRescueRequiresDeclaration(t *testing.T) {
	registryPath := filepath.Join(t.TempDir(), "registry.json")
	caller := startTestManager(t, registryPath)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	dir, _ := makeRescuePluginDir(t, "")
	if _, err := caller.Request(ctx, "supervisor:_:upsert", map[string]any{"id": "plain", "path": dir}, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if entry := listEntry(t, caller, "plain"); entry["rescue"] != nil {
		t.Fatalf("plugin without plugin.json rescue must not list one: %#v", entry)
	}
	_, err := caller.Request(ctx, "supervisor:_:rescue", map[string]any{"id": "plain"}, 5*time.Second)
	var rpcErr *busclient.RPCError
	if !errors.As(err, &rpcErr) || rpcErr.Code != "no_rescue" {
		t.Fatalf("rescue without declaration must fail with no_rescue, got %v", err)
	}
	if _, err := caller.Request(ctx, "supervisor:_:rescue", map[string]any{"id": "missing"}, 5*time.Second); err == nil {
		t.Fatal("rescue on an unknown plugin must fail")
	}
}

func TestReadRescueSpecValidation(t *testing.T) {
	dir := t.TempDir()
	if got := readRescueSpec(dir); got != nil {
		t.Fatalf("missing plugin.json must yield nil, got %#v", got)
	}
	for name, content := range map[string]string{
		"invalid json":   `{`,
		"empty command":  `{"rescue":{"command":[]}}`,
		"blank argv":     `{"rescue":{"command":["backend/run","  "]}}`,
		"oversized hint": `{"rescue":{"command":["x"],"hint":"` + strings.Repeat("h", rescueHintLimit+1) + `"}}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readRescueSpec(dir); got != nil {
			t.Fatalf("%s must yield nil, got %#v", name, got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), []byte(`{"rescue":{"label":"l","hint":"h","command":["backend/run","--rescue"]}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got := readRescueSpec(dir)
	if got == nil || got.Label != "l" || got.Hint != "h" || len(got.Command) != 2 {
		t.Fatalf("valid rescue spec rejected: %#v", got)
	}
}
