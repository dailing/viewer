package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func mcpCall(t *testing.T, handler *MCPHandler, id int, method string, params any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("MCP HTTP status = %d: %s", response.Code, response.Body.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func TestAgentMCPToolsAndSnapshotWorkflow(t *testing.T) {
	service, _, _ := newTestService(t)
	handler := &MCPHandler{service: service, kind: "agent"}
	initialized := mcpCall(t, handler, 1, "initialize", map[string]any{"protocolVersion": "2025-03-26"})
	if initialized["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "viewer-phone-agent" {
		t.Fatalf("initialize = %+v", initialized)
	}
	listed := mcpCall(t, handler, 2, "tools/list", map[string]any{})
	tools := listed["result"].(map[string]any)["tools"].([]any)
	if len(tools) != len(agentMCPTools) || len(agentMCPTools) < 14 {
		t.Fatalf("Agent tool count = %d", len(tools))
	}
	required := mcpCall(t, handler, 3, "tools/call", map[string]any{"name": "phone_require", "arguments": map[string]any{"device_id": testDeviceID()}})
	result := required["result"].(map[string]any)
	structured := result["structuredContent"].(map[string]any)
	lease := structured["lease_id"].(string)
	snapshot := mcpCall(t, handler, 4, "tools/call", map[string]any{"name": "phone_snapshot", "arguments": map[string]any{"device_id": testDeviceID(), "lease_id": lease}})
	if snapshot["result"].(map[string]any)["isError"] == true {
		t.Fatalf("snapshot failed: %+v", snapshot)
	}
	tapped := mcpCall(t, handler, 5, "tools/call", map[string]any{"name": "phone_tap", "arguments": map[string]any{"device_id": testDeviceID(), "lease_id": lease, "snapshot_id": "stale", "element_id": "e1"}})
	if tapped["result"].(map[string]any)["isError"] != true {
		t.Fatal("MCP accepted stale snapshot")
	}
}

func TestControlMCPUsesHumanLease(t *testing.T) {
	service, android, _ := newTestService(t)
	handler := &MCPHandler{service: service, kind: "control"}
	listed := mcpCall(t, handler, 1, "tools/list", map[string]any{})
	if len(listed["result"].(map[string]any)["tools"].([]any)) != len(controlMCPTools) {
		t.Fatal("control tool list mismatch")
	}
	denied := mcpCall(t, handler, 2, "tools/call", map[string]any{"name": "phone_action", "arguments": map[string]any{"device_id": testDeviceID(), "viewer_id": "remote", "action": "key", "key": "home"}})
	if denied["result"].(map[string]any)["isError"] != true {
		t.Fatal("control action worked without lease")
	}
	mcpCall(t, handler, 3, "tools/call", map[string]any{"name": "phone_control", "arguments": map[string]any{"device_id": testDeviceID(), "viewer_id": "remote", "takeover": true}})
	accepted := mcpCall(t, handler, 4, "tools/call", map[string]any{"name": "phone_action", "arguments": map[string]any{"device_id": testDeviceID(), "viewer_id": "remote", "action": "key", "key": "home"}})
	if accepted["result"].(map[string]any)["isError"] == true || len(android.actions) == 0 {
		t.Fatalf("human MCP action failed: %+v", accepted)
	}
}

func TestScreenshotArtifactAndMCPImage(t *testing.T) {
	service, _, _ := newTestService(t)
	lease := requireAgent(t, service)
	artifact, err := service.Screenshot(context.Background(), testDeviceID())
	if err != nil || artifact["path"] == "" || artifact["data_base64"] != nil {
		t.Fatalf("bus screenshot = %+v, %v", artifact, err)
	}
	handler := &MCPHandler{service: service, kind: "agent"}
	response := mcpCall(t, handler, 1, "tools/call", map[string]any{"name": "phone_screenshot", "arguments": map[string]any{"device_id": testDeviceID(), "lease_id": lease}})
	content := response["result"].(map[string]any)["content"].([]any)
	if len(content) != 2 || content[1].(map[string]any)["type"] != "image" {
		t.Fatalf("MCP screenshot content = %+v", content)
	}
}

func TestMCPConfigValidation(t *testing.T) {
	config := defaultMCPConfig()
	if config.Agent.Port == defaultAgentMCPPort && config.Control.Port == defaultControlMCPPort && config.Agent.Port == config.Control.Port {
		t.Fatal("default MCP ports conflict")
	}
	config.Agent.Port = config.Control.Port
	config.Control.Enabled = true
	if _, err := normalizeMCPConfig(config); err == nil {
		t.Fatal("conflicting enabled MCP ports accepted")
	}
}
