package main

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"strings"
	"time"
)

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type mcpTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

var deviceIDProperty = map[string]any{"type": "string", "pattern": "^dv_[A-Z2-7]{26}$", "description": "Stable id of the managed Android device."}
var phoneLeaseProperty = map[string]any{"type": "string", "description": "Lease returned by phone_require."}

func schema(required []string, properties map[string]any) map[string]any {
	return map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": properties}
}

func withPhoneIDs(extra map[string]any) map[string]any {
	result := map[string]any{"device_id": deviceIDProperty, "lease_id": phoneLeaseProperty}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

func withViewerID(extra map[string]any) map[string]any {
	result := map[string]any{"device_id": deviceIDProperty, "viewer_id": map[string]any{"type": "string", "minLength": 1}}
	for key, value := range extra {
		result[key] = value
	}
	return result
}

var agentMCPTools = []mcpTool{
	{Name: "phone_status", Description: "Return state for one managed Android device. This is the only Agent tool that does not require a lease.", InputSchema: schema([]string{"device_id"}, map[string]any{"device_id": deviceIDProperty})},
	{Name: "phone_require", Description: "Acquire or renew the exclusive Agent lease for one exact device. Never waits or substitutes another device.", InputSchema: schema([]string{"device_id"}, withPhoneIDs(nil))},
	{Name: "phone_release", Description: "Release the Agent lease. The Android device, virtual-machine power state and its apps remain untouched.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(nil))},
	{Name: "phone_snapshot", Description: "Read Android visible text and interactive elements. Returned element ids are valid only with snapshot_id and become stale after actions.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(map[string]any{"max_chars": map[string]any{"type": "integer", "minimum": 1000, "maximum": 50000}, "max_elements": map[string]any{"type": "integer", "minimum": 1, "maximum": 500}}))},
	{Name: "phone_screenshot", Description: "Capture the exact device screen as PNG image content.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(nil))},
	{Name: "phone_tap", Description: "Tap an element from a current snapshot, or physical display coordinates x/y. Prefer snapshot element ids.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(map[string]any{"snapshot_id": map[string]any{"type": "string"}, "element_id": map[string]any{"type": "string"}, "x": map[string]any{"type": "integer", "minimum": 0}, "y": map[string]any{"type": "integer", "minimum": 0}}))},
	{Name: "phone_type", Description: "Tap a non-password text element from a current snapshot and enter single-line text with ADB. Password fields are rejected; Unicode support depends on the device input implementation.", InputSchema: schema([]string{"device_id", "lease_id", "snapshot_id", "element_id", "text"}, withPhoneIDs(map[string]any{"snapshot_id": map[string]any{"type": "string"}, "element_id": map[string]any{"type": "string"}, "text": map[string]any{"type": "string", "minLength": 1, "maxLength": 4096}}))},
	{Name: "phone_swipe", Description: "Swipe in a direction or between physical display coordinates.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(map[string]any{"direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}}, "x": map[string]any{"type": "integer"}, "y": map[string]any{"type": "integer"}, "end_x": map[string]any{"type": "integer"}, "end_y": map[string]any{"type": "integer"}, "duration_ms": map[string]any{"type": "integer", "minimum": 50, "maximum": 5000}}))},
	{Name: "phone_key", Description: "Send a supported Android key such as back, home, recents, enter, delete, tab, space, d-pad, power or volume.", InputSchema: schema([]string{"device_id", "lease_id", "key"}, withPhoneIDs(map[string]any{"key": map[string]any{"type": "string", "enum": []string{"back", "home", "recents", "enter", "delete", "forward_delete", "tab", "space", "up", "down", "left", "right", "power", "volume_up", "volume_down", "mute", "menu", "search"}}}))},
	{Name: "phone_launch", Description: "Launch an installed Android package without resetting its data.", InputSchema: schema([]string{"device_id", "lease_id", "package"}, withPhoneIDs(map[string]any{"package": map[string]any{"type": "string", "minLength": 1}}))},
	{Name: "phone_open_link", Description: "Open an absolute HTTP(S) link through Android VIEW intent.", InputSchema: schema([]string{"device_id", "lease_id", "url"}, withPhoneIDs(map[string]any{"url": map[string]any{"type": "string", "format": "uri"}}))},
	{Name: "phone_notifications", Description: "Expand Android notification shade.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(nil))},
	{Name: "phone_apps", Description: "List installed package names on the exact device.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(nil))},
	{Name: "phone_wait", Description: "Wait until visible UI text appears, up to 30 seconds. The returned state is unknown after timeout; inspect a fresh snapshot.", InputSchema: schema([]string{"device_id", "lease_id", "text"}, withPhoneIDs(map[string]any{"text": map[string]any{"type": "string", "minLength": 1}, "timeout_ms": map[string]any{"type": "integer", "minimum": 100, "maximum": 30000}}))},
	{Name: "phone_handoff", Description: "Release Agent control for human takeover. After resume, require and snapshot again.", InputSchema: schema([]string{"device_id", "lease_id"}, withPhoneIDs(nil))},
}

var controlMCPTools = []mcpTool{
	{Name: "phone_devices", Description: "List known Android devices and their management state. Local AVD lifecycle is managed by humans in Viewer Phone settings, not MCP.", InputSchema: schema(nil, map[string]any{})},
	{Name: "phone_watch", Description: "Start or join the shared WebRTC device stream and return a short-lived media ticket.", InputSchema: schema([]string{"device_id", "viewer_id"}, withViewerID(map[string]any{"max_size": map[string]any{"type": "integer"}, "bitrate_kbps": map[string]any{"type": "integer"}, "restart": map[string]any{"type": "boolean"}}))},
	{Name: "phone_unwatch", Description: "Stop this viewer and release its human lease; other viewers may continue watching.", InputSchema: schema([]string{"device_id", "viewer_id"}, withViewerID(nil))},
	{Name: "phone_control", Description: "Acquire or renew human control. takeover=true explicitly revokes Agent control.", InputSchema: schema([]string{"device_id", "viewer_id"}, withViewerID(map[string]any{"takeover": map[string]any{"type": "boolean"}}))},
	{Name: "phone_action", Description: "Run one human-owned phone action. Coordinates for tap/swipe are normalized to 0..1; actions match the Phone video page buttons.", InputSchema: schema([]string{"device_id", "viewer_id", "action"}, withViewerID(map[string]any{"action": map[string]any{"type": "string", "enum": []string{"tap", "swipe", "type", "key", "launch", "open_link", "notifications"}}, "x": map[string]any{"type": "number"}, "y": map[string]any{"type": "number"}, "end_x": map[string]any{"type": "number"}, "end_y": map[string]any{"type": "number"}, "duration_ms": map[string]any{"type": "integer"}, "direction": map[string]any{"type": "string", "enum": []string{"up", "down", "left", "right"}}, "text": map[string]any{"type": "string"}, "key": map[string]any{"type": "string"}, "package": map[string]any{"type": "string"}, "url": map[string]any{"type": "string"}}))},
	{Name: "phone_screenshot", Description: "Capture the current device as PNG without changing control ownership.", InputSchema: schema([]string{"device_id"}, map[string]any{"device_id": deviceIDProperty})},
}

type MCPHandler struct {
	service *Service
	kind    string
}

func (h *MCPHandler) tools() []mcpTool {
	if h.kind == "control" {
		return controlMCPTools
	}
	return agentMCPTools
}

func (h *MCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "MCP uses POST /mcp", http.StatusMethodNotAllowed)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "MCP requires application/json", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var request mcpRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.JSONRPC != "2.0" || request.Method == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "invalid JSON-RPC request"}})
		return
	}
	if len(request.ID) == 0 || string(request.ID) == "null" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	result, rpcErr := h.dispatch(r.Context(), request.Method, request.Params)
	response := map[string]any{"jsonrpc": "2.0", "id": request.ID}
	if rpcErr != nil {
		response["error"] = rpcErr
	} else {
		response["result"] = result
	}
	writeJSON(w, http.StatusOK, response)
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (h *MCPHandler) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, *rpcError) {
	switch method {
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(raw, &params)
		version := params.ProtocolVersion
		switch version {
		case "2024-11-05", "2025-03-26", "2025-06-18":
		default:
			version = "2025-03-26"
		}
		instructions := "Use only the exact managed device_id. Call phone_require, then phone_snapshot. Pass snapshot_id and element_id to element actions; take a fresh snapshot after every action. Passwords, verification codes, payment and authorization belong to the human. human_in_control, invalid_lease and device_busy are handoff signals, not retry invitations. Release in cleanup and require again after human resume. device_not_managed means a human must enable the device in Phone settings."
		if h.kind == "control" {
			instructions = "This is the low-level human-control MCP. Only devices enabled in Phone settings accept watch/control. Watch video through Viewer WebRTC, acquire human control before actions, and use normalized coordinates. Explicit takeover revokes Agent control and invalidates its snapshots. Local AVD creation, power and deletion belong to human Phone settings, not MCP."
		}
		return map[string]any{"protocolVersion": version, "capabilities": map[string]any{"tools": map[string]any{"listChanged": false}}, "serverInfo": map[string]any{"name": "viewer-phone-" + h.kind, "version": "0.1.0"}, "instructions": instructions}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": h.tools()}, nil
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(raw, &params); err != nil || params.Name == "" {
			return nil, &rpcError{Code: -32602, Message: "invalid tools/call params"}
		}
		result, err := h.callTool(ctx, params.Name, params.Arguments)
		if err != nil {
			payload := map[string]any{"ok": false, "error": err.Error()}
			text, _ := json.Marshal(payload)
			return map[string]any{"content": []map[string]any{{"type": "text", "text": string(text)}}, "structuredContent": payload, "isError": true}, nil
		}
		structured := result
		content := []map[string]any{}
		if object, ok := result.(map[string]any); ok && stringField(object, "data_base64") != "" {
			copyObject := make(map[string]any, len(object))
			for key, value := range object {
				copyObject[key] = value
			}
			data := stringField(copyObject, "data_base64")
			delete(copyObject, "data_base64")
			structured = copyObject
			content = append(content, map[string]any{"type": "image", "data": data, "mimeType": stringField(object, "mime_type")})
		}
		text, _ := json.Marshal(structured)
		content = append([]map[string]any{{"type": "text", "text": string(text)}}, content...)
		return map[string]any{"content": content, "structuredContent": structured, "isError": false}, nil
	default:
		return nil, &rpcError{Code: -32601, Message: "method not found"}
	}
}

func (h *MCPHandler) callTool(ctx context.Context, name string, args map[string]any) (any, error) {
	if h.kind == "control" {
		return h.callControl(ctx, name, args)
	}
	deviceID := stringField(args, "device_id")
	if deviceID == "" {
		return nil, errorf("invalid_request", "device_id is required")
	}
	if name == "phone_status" {
		return h.service.DeviceStatus(deviceID)
	}
	if name == "phone_require" {
		return h.service.Require(deviceID, stringField(args, "lease_id"))
	}
	leaseID := stringField(args, "lease_id")
	if leaseID == "" {
		return nil, errorf("invalid_request", "lease_id is required; call phone_require first")
	}
	switch name {
	case "phone_release", "phone_handoff":
		if err := h.service.Release(deviceID, leaseID); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true, "device_id": deviceID, "released": true}, nil
	case "phone_snapshot":
		return h.service.Snapshot(ctx, deviceID, leaseID, args)
	case "phone_screenshot":
		return h.service.AgentScreenshot(ctx, deviceID, leaseID)
	case "phone_apps":
		return h.service.Apps(ctx, deviceID, leaseID)
	case "phone_wait":
		return h.service.WaitText(ctx, deviceID, leaseID, stringField(args, "text"), intField(args, "timeout_ms"))
	}
	payload := map[string]any{"action": strings.TrimPrefix(name, "phone_")}
	for key, value := range args {
		if key != "device_id" && key != "lease_id" {
			payload[key] = value
		}
	}
	for _, tool := range agentMCPTools {
		if tool.Name == name {
			actionCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
			defer cancel()
			return h.service.AgentAction(actionCtx, deviceID, leaseID, payload)
		}
	}
	return nil, errorf("unknown_tool", "unknown phone Agent tool %q", name)
}

func (h *MCPHandler) callControl(ctx context.Context, name string, args map[string]any) (any, error) {
	if name == "phone_devices" {
		return h.service.State(), nil
	}
	deviceID := stringField(args, "device_id")
	if deviceID == "" {
		return nil, errorf("invalid_request", "device_id is required")
	}
	if name == "phone_screenshot" {
		return h.service.Screenshot(ctx, deviceID)
	}
	viewerID := stringField(args, "viewer_id")
	if viewerID == "" {
		return nil, errorf("invalid_request", "viewer_id is required")
	}
	switch name {
	case "phone_watch":
		return h.service.Watch(ctx, deviceID, viewerID, args)
	case "phone_unwatch":
		h.service.Unwatch(deviceID, viewerID)
		return map[string]any{"ok": true}, nil
	case "phone_control":
		takeover, _ := args["takeover"].(bool)
		return h.service.HumanControl(deviceID, viewerID, takeover)
	case "phone_action":
		return h.service.HumanAction(ctx, deviceID, viewerID, args)
	default:
		return nil, errorf("unknown_tool", "unknown phone control tool %q", name)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
