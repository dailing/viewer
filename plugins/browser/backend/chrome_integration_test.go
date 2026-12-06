package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newIntegrationChrome(t *testing.T) *ChromeManager {
	t.Helper()
	if os.Getenv("VIEWER_BROWSER_INTEGRATION") != "1" {
		t.Skip("set VIEWER_BROWSER_INTEGRATION=1 for real Chrome integration")
	}
	manager, err := NewChromeManager(ChromeConfig{ProfileDir: filepath.Join(t.TempDir(), "profile")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(manager.Close)
	return manager
}

func browserFixtureServer(t *testing.T) *httptest.Server {
	t.Helper()
	fixture, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "fixtures", "browser_actions.html"))
	if err != nil {
		t.Fatal(err)
	}
	frame, err := os.ReadFile(filepath.Join("..", "..", "..", "scripts", "fixtures", "browser_frame.html"))
	if err != nil {
		t.Fatal(err)
	}
	crossServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write(frame)
	}))
	t.Cleanup(crossServer.Close)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/frame.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write(frame)
		case "/download.txt":
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Disposition", "attachment; filename=fixture-download.txt")
			_, _ = fmt.Fprint(w, "downloaded fixture content\n")
		default:
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(strings.ReplaceAll(string(fixture), "{{CROSS_ORIGIN}}", crossServer.URL)))
		}
	}))
	return server
}

func integrationAction(t *testing.T, page PageDriver, action string, payload map[string]any) map[string]any {
	t.Helper()
	result, err := page.Execute(context.Background(), action, payload)
	if err != nil {
		t.Fatalf("%s failed: %v", action, err)
	}
	object, ok := result.(map[string]any)
	if !ok {
		t.Fatalf("%s result = %#v", action, result)
	}
	return object
}

func integrationSnapshot(t *testing.T, page PageDriver) map[string]any {
	t.Helper()
	return integrationAction(t, page, "snapshot", map[string]any{})
}

func integrationElement(t *testing.T, snapshot map[string]any, text string) string {
	t.Helper()
	for _, raw := range snapshot["elements"].([]any) {
		element := raw.(map[string]any)
		if strings.Contains(stringField(element, "text"), text) {
			return stringField(element, "id")
		}
	}
	t.Fatalf("element containing %q not found in %#v", text, snapshot["elements"])
	return ""
}

func integrationElementPayload(snapshot map[string]any, elementID string) map[string]any {
	return map[string]any{"snapshot_id": snapshot["snapshot_id"], "element_id": elementID}
}

func TestChromeAdvancedActions(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_actions", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())

	snapshot := integrationSnapshot(t, page)
	payload := integrationElementPayload(snapshot, integrationElement(t, snapshot, "Ordinary name"))
	payload["text"], payload["clear"] = "Alice", true
	integrationAction(t, page, "type", payload)
	snapshot = integrationSnapshot(t, page)
	for _, raw := range snapshot["elements"].([]any) {
		element := raw.(map[string]any)
		if stringField(element, "text") == "Ordinary name" && stringField(element, "value") != "Alice" {
			t.Fatalf("typed value = %#v", element)
		}
	}

	choice := integrationElementPayload(snapshot, integrationElement(t, snapshot, "One Two Three"))
	options := integrationAction(t, page, "dropdown_options", choice)
	if len(options["options"].([]any)) != 3 {
		t.Fatalf("options = %#v", options)
	}
	choice["values"] = []string{"two"}
	integrationAction(t, page, "select", choice)

	snapshot = integrationSnapshot(t, page)
	mouseCases := []struct {
		element string
		action  string
		wait    string
	}{
		{"Click counter", "click", "1 clicks"},
		{"Double click", "double_click", "double clicked"},
		{"Right click", "right_click", "right clicked"},
		{"Hover target", "hover", "hovered"},
	}
	for _, test := range mouseCases {
		t.Run(test.action, func(t *testing.T) {
			integrationAction(t, page, test.action, integrationElementPayload(snapshot, integrationElement(t, snapshot, test.element)))
			integrationAction(t, page, "wait", map[string]any{"text": test.wait})
		})
	}

	keyPayload := integrationElementPayload(snapshot, integrationElement(t, snapshot, "Focus and send keys"))
	integrationAction(t, page, "click", keyPayload)
	for _, chord := range []string{"a", "Control+a", "Delete"} {
		integrationAction(t, page, "send_keys", map[string]any{"keys": chord})
	}
	integrationAction(t, page, "find_text", map[string]any{"text": "Unique text needle"})

	snapshot = integrationSnapshot(t, page)
	passwordID := ""
	for _, raw := range snapshot["elements"].([]any) {
		element := raw.(map[string]any)
		if stringField(element, "input_type") == "password" {
			passwordID = stringField(element, "id")
		}
	}
	if passwordID == "" {
		t.Fatal("password element missing")
	}
	integrationAction(t, page, "click", integrationElementPayload(snapshot, passwordID))
	if _, err := page.Execute(ctx, "send_keys", map[string]any{"keys": "x"}); err == nil {
		t.Fatal("password keyboard input unexpectedly succeeded")
	} else {
		requireErrorCode(t, err, "sensitive_field")
	}
}

func TestChromePasswordManagerPreferences(t *testing.T) {
	manager := newIntegrationChrome(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_password_preferences", "about:blank", defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	assertPasswordManagerPreferences(t, filepath.Join(manager.config.ProfileDir, "Default", "Preferences"))
}

func TestChromeHumanInputEvents(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_human_input", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())

	point := func(selector string) map[string]any {
		result := integrationAction(t, page, "evaluate", map[string]any{"expression": `(() => { const rect = document.querySelector(` + strconvQuote(selector) + `).getBoundingClientRect(); return {x:rect.left + rect.width / 2, y:rect.top + rect.height / 2}; })()`})
		value := result["value"].(map[string]any)
		return map[string]any{"x": value["x"], "y": value["y"]}
	}
	click := func(selector string) {
		event := point(selector)
		for _, eventType := range []string{"mousePressed", "mouseReleased"} {
			event["type"] = eventType
			event["button"] = "left"
			event["buttons"] = 0
			if eventType == "mousePressed" {
				event["buttons"] = 1
			}
			if err := page.Input(ctx, event); err != nil {
				t.Fatalf("human %s on %s failed: %v", eventType, selector, err)
			}
		}
	}

	click("#click-target")
	clicked := false
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		clickState := integrationAction(t, page, "evaluate", map[string]any{"expression": `document.getElementById("click-count").textContent`})
		if clickState["value"] == "1 clicks" {
			clicked = true
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !clicked {
		t.Fatal("human mouse press/release did not click the fixture button")
	}
	click("#name")
	if err := page.Input(ctx, map[string]any{"type": "insertText", "text": "Manual keyboard"}); err != nil {
		t.Fatal(err)
	}
	typed := integrationAction(t, page, "evaluate", map[string]any{"expression": `document.getElementById("name").value`})
	if typed["value"] != "Manual keyboard" {
		t.Fatalf("human text input = %#v", typed["value"])
	}
	for _, event := range []map[string]any{
		{"type": "keyDown", "key": "a", "code": "KeyA", "keyCode": 65, "modifiers": 2},
		{"type": "keyUp", "key": "a", "code": "KeyA", "keyCode": 65, "modifiers": 2},
		{"type": "keyDown", "key": "Backspace", "code": "Backspace", "keyCode": 8},
		{"type": "keyUp", "key": "Backspace", "code": "Backspace", "keyCode": 8},
	} {
		if err := page.Input(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	result := integrationAction(t, page, "evaluate", map[string]any{"expression": `document.getElementById("name").value`})
	if result["value"] != "" {
		t.Fatalf("human keyboard input did not edit the focused field: %#v", result["value"])
	}
	click("#password")
	if err := page.Input(ctx, map[string]any{"type": "insertText", "text": "manual-test-only"}); err != nil {
		t.Fatal(err)
	}
	password := integrationAction(t, page, "evaluate", map[string]any{"expression": `document.getElementById("password").value`})
	if password["value"] != "manual-test-only" {
		t.Fatal("password-manager preferences blocked manual password entry")
	}
}

func integrationChannelDelta(a, b uint32) int64 {
	if a > b {
		return int64(a - b)
	}
	return int64(b - a)
}

func TestChromeContentCaptureMatchesViewport(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, `<!doctype html><title>Capture grid</title><style>html,body{margin:0}div{height:25vh}#a{background:#f00}#b{background:#0f0}#c{background:#00f}#d{background:#ff0}</style><div id=a>capture ready</div><div id=b></div><div id=c></div><div id=d></div>`)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	viewport := Viewport{CSSWidth: 800, CSSHeight: 600, PixelWidth: 1200, PixelHeight: 900, RenderScale: 1.5, PageZoom: 1}
	page, err := manager.OpenPage(ctx, "pg_content_capture", server.URL, viewport)
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	integrationAction(t, page, "wait", map[string]any{"text": "capture ready"})
	chrome := page.(*chromePage)
	if chrome.captureTop <= 0 {
		t.Fatal("Chrome content capture did not measure the browser toolbar")
	}

	// Newer Chrome versions may defer the first native X11 paint until a
	// compositor screenshot requests a frame.
	integrationAction(t, page, "screenshot", map[string]any{"format": "png"})

	captureDir := t.TempDir()
	capturePath := filepath.Join(captureDir, "x11-content-2.png")
	capturePattern := filepath.Join(captureDir, "x11-content-%d.png")
	command := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error",
		"-f", "x11grab", "-window_id", fmt.Sprint(chrome.xid),
		"-framerate", "10", "-video_size", fmt.Sprintf("%dx%d", viewport.CSSWidth, viewport.CSSHeight+chrome.captureTop),
		"-draw_mouse", "0", "-i", manager.display,
		"-vf", fmt.Sprintf("crop=%d:%d:0:%d,scale=%d:%d", viewport.CSSWidth, viewport.CSSHeight, chrome.captureTop, viewport.PixelWidth, viewport.PixelHeight),
		"-frames:v", "2", "-y", capturePattern,
	)
	command.Env = append(command.Environ(), "DISPLAY="+manager.display)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("capture X11 content: %v: %s", err, output)
	}
	captureData, err := os.ReadFile(capturePath)
	if err != nil {
		t.Fatal(err)
	}
	captured, err := png.Decode(bytes.NewReader(captureData))
	if err != nil {
		t.Fatal(err)
	}
	screenshot := integrationAction(t, page, "screenshot", map[string]any{"format": "png"})
	screenshotData, err := base64.StdEncoding.DecodeString(stringField(screenshot, "data"))
	if err != nil {
		t.Fatal(err)
	}
	expected, err := png.Decode(bytes.NewReader(screenshotData))
	if err != nil {
		t.Fatal(err)
	}
	if captured.Bounds().Dx() != viewport.PixelWidth || captured.Bounds().Dy() != viewport.PixelHeight || captured.Bounds() != expected.Bounds() {
		t.Fatalf("capture bounds = %v, CDP screenshot bounds = %v", captured.Bounds(), expected.Bounds())
	}

	stepX, stepY := max(1, viewport.PixelWidth/32), max(1, viewport.PixelHeight/32)
	var difference, samples int64
	for y := 0; y < viewport.PixelHeight; y += stepY {
		for x := 0; x < viewport.PixelWidth; x += stepX {
			cr, cg, cb, ca := captured.At(x, y).RGBA()
			er, eg, eb, ea := expected.At(x, y).RGBA()
			difference += integrationChannelDelta(cr, er) + integrationChannelDelta(cg, eg) + integrationChannelDelta(cb, eb) + integrationChannelDelta(ca, ea)
			samples += 4
		}
	}
	meanDifference := float64(difference) / float64(samples*65535)
	if meanDifference > 0.005 {
		t.Fatalf("X11 content differs from CDP viewport (mean channel difference %.4f); capture is offset", meanDifference)
	}
}

func TestChromeDialogsRequireHuman(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_dialogs", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	chrome := page.(*chromePage)
	for _, test := range []struct {
		button string
		detail string
	}{{"Open alert", "Fixture alert"}, {"Open confirm", "Fixture confirm"}, {"Open prompt", "Fixture prompt"}} {
		t.Run(test.button, func(t *testing.T) {
			snapshot := integrationSnapshot(t, page)
			if _, clickErr := page.Execute(ctx, "click", integrationElementPayload(snapshot, integrationElement(t, snapshot, test.button))); clickErr != nil {
				requireErrorCode(t, clickErr, "human_required")
			}
			started := time.Now()
			var actionErr error
			for time.Since(started) < 2*time.Second {
				_, actionErr = page.Execute(ctx, "snapshot", map[string]any{})
				if actionErr != nil {
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if actionErr == nil {
				t.Fatal("dialog did not block the next browser action")
			}
			requireErrorCode(t, actionErr, "human_required")
			if time.Since(started) > 2*time.Second {
				t.Fatal("dialog action approached the CDP timeout")
			}
			if required := chrome.HumanRequired(); stringField(required, "kind") != "dialog" || !strings.Contains(stringField(required, "detail"), test.detail) {
				t.Fatalf("dialog state = %#v", required)
			}
			if _, err := chrome.conn.call(ctx, "Page.handleJavaScriptDialog", map[string]any{"accept": true, "promptText": "human test response"}, nil); err != nil {
				t.Fatalf("test harness could not simulate human dialog handling: %v", err)
			}
			for deadline := time.Now().Add(2 * time.Second); chrome.HumanRequired() != nil && time.Now().Before(deadline); {
				time.Sleep(25 * time.Millisecond)
			}
			if required := chrome.HumanRequired(); required != nil {
				t.Fatalf("dialog state did not clear: %#v", required)
			}
			integrationSnapshot(t, page)
		})
	}
}

func TestChromeShadowDOMAndFrames(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_frames", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())

	snapshot := integrationSnapshot(t, page)
	if len(snapshot["frames"].([]map[string]any)) != 3 {
		t.Fatalf("frame metadata = %#v; warnings=%#v", snapshot["frames"], snapshot["frame_warnings"])
	}
	if warnings := snapshot["frame_warnings"].([]string); len(warnings) != 0 {
		t.Fatalf("frame warnings = %#v", warnings)
	}
	if !strings.Contains(stringField(snapshot, "text"), "shadow ready") {
		t.Fatalf("shadow text missing from aggregate snapshot: %q", snapshot["text"])
	}
	frameForURL := func(rawURL string) string {
		for _, raw := range snapshot["frames"].([]map[string]any) {
			if strings.HasPrefix(stringField(raw, "url"), rawURL) && stringField(raw, "parent_frame_id") != "" {
				return stringField(raw, "frame_id")
			}
		}
		t.Fatalf("frame with URL prefix %q missing: %#v", rawURL, snapshot["frames"])
		return ""
	}
	sameFrameID := frameForURL(server.URL + "/frame.html")
	crossFrameID := ""
	for _, raw := range snapshot["frames"].([]map[string]any) {
		frameID := stringField(raw, "frame_id")
		if parent := stringField(raw, "parent_frame_id"); parent != "" && frameID != sameFrameID {
			crossFrameID = frameID
		}
	}
	if crossFrameID == "" {
		t.Fatal("cross-origin frame missing")
	}

	shadowID := integrationElement(t, snapshot, "Shadow input")
	shadowPayload := integrationElementPayload(snapshot, shadowID)
	shadowPayload["text"] = "shadow value"
	integrationAction(t, page, "fill", shadowPayload)
	integrationAction(t, page, "click", integrationElementPayload(snapshot, integrationElement(t, snapshot, "Shadow button")))

	frameElement := func(frameID, text string) map[string]any {
		for _, raw := range snapshot["elements"].([]any) {
			element := raw.(map[string]any)
			if stringField(element, "frame_id") == frameID && strings.Contains(stringField(element, "text"), text) {
				return integrationElementPayload(snapshot, stringField(element, "id"))
			}
		}
		t.Fatalf("element %q missing in frame %s: %#v", text, frameID, snapshot["elements"])
		return nil
	}
	for _, test := range []struct {
		frameID string
		value   string
	}{{sameFrameID, "same value"}, {crossFrameID, "cross value"}} {
		input := frameElement(test.frameID, "Frame input")
		input["text"] = test.value
		integrationAction(t, page, "fill", input)
		integrationAction(t, page, "click", frameElement(test.frameID, "Frame button"))
		result := integrationAction(t, page, "evaluate", map[string]any{"frame_id": test.frameID, "expression": `({value:document.getElementById("frame-input").value,output:document.getElementById("frame-output").textContent})`})
		value := result["value"].(map[string]any)
		if stringField(value, "value") != test.value || stringField(value, "output") != "frame clicked" {
			t.Fatalf("frame action result = %#v", value)
		}
	}
	shadowResult := integrationAction(t, page, "evaluate", map[string]any{"expression": `({value:document.getElementById("shadow-host").shadowRoot.getElementById("shadow-input").value,output:document.getElementById("shadow-host").shadowRoot.getElementById("shadow-output").textContent})`})
	if value := shadowResult["value"].(map[string]any); stringField(value, "value") != "shadow value" || stringField(value, "output") != "shadow clicked" {
		t.Fatalf("shadow action result = %#v", value)
	}

	stale := frameElement(sameFrameID, "Frame button")
	integrationAction(t, page, "evaluate", map[string]any{"expression": `document.getElementById("same-frame").src="/frame.html?navigated=1"`})
	var staleErr error
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		_, staleErr = page.Execute(ctx, "click", stale)
		if staleErr != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if staleErr == nil {
		t.Fatal("navigated frame accepted an old snapshot element")
	}

	bounded := integrationAction(t, page, "snapshot", map[string]any{"max_elements": 10, "max_chars": 1000})
	if len(bounded["elements"].([]any)) != 10 {
		t.Fatalf("aggregate element budget = %d", len(bounded["elements"].([]any)))
	}
}

func TestChromePageScopedTabs(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/two" {
			_, _ = fmt.Fprint(w, "<title>Two</title><h1>Two</h1>")
		} else {
			_, _ = fmt.Fprint(w, `<title>One</title><h1>One</h1><a href="/two" target="_blank">Open two</a>`)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_tabs", server.URL+"/one", defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	initial := integrationAction(t, page, "list_tabs", map[string]any{})
	initialTabs := initial["tabs"].([]map[string]any)
	if len(initialTabs) != 1 {
		t.Fatalf("initial tabs = %#v", initial)
	}
	firstID := stringField(initialTabs[0], "tab_id")
	created := integrationAction(t, page, "new_tab", map[string]any{"url": server.URL + "/two"})
	secondID := stringField(created, "tab_id")
	if secondID == "" || secondID == firstID {
		t.Fatalf("created tab = %#v", created)
	}
	integrationAction(t, page, "wait", map[string]any{"text": "Two"})
	integrationAction(t, page, "switch_tab", map[string]any{"tab_id": firstID})
	integrationAction(t, page, "wait", map[string]any{"text": "One"})

	chrome := page.(*chromePage)
	if _, err := manager.browser.call(ctx, "Target.activateTarget", map[string]any{"targetId": chrome.tabs[secondID].targetID}, nil); err != nil {
		t.Fatal(err)
	}
	var visibilityErr error
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		_, visibilityErr = page.Execute(ctx, "snapshot", map[string]any{})
		if visibilityErr != nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if visibilityErr == nil {
		t.Fatal("hidden tab action unexpectedly succeeded")
	} else {
		requireErrorCode(t, visibilityErr, "active_tab_changed")
	}
	if err := chrome.AcquireControl(ctx); err != nil {
		t.Fatalf("new lease did not adopt the human-visible tab: %v", err)
	}
	if chrome.activeTabID != secondID {
		t.Fatalf("new lease active tab = %s, want %s", chrome.activeTabID, secondID)
	}
	integrationAction(t, page, "wait", map[string]any{"text": "Two"})
	integrationAction(t, page, "close_tab", map[string]any{"tab_id": secondID})
	remaining := integrationAction(t, page, "list_tabs", map[string]any{})
	if len(remaining["tabs"].([]map[string]any)) != 1 {
		t.Fatalf("remaining tabs = %#v", remaining)
	}
	popupSnapshot := integrationSnapshot(t, page)
	integrationAction(t, page, "click", integrationElementPayload(popupSnapshot, integrationElement(t, popupSnapshot, "Open two")))
	var popupTabs []map[string]any
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		popupTabs = integrationAction(t, page, "list_tabs", map[string]any{})["tabs"].([]map[string]any)
		if len(popupTabs) == 2 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(popupTabs) != 2 {
		t.Fatalf("same-window popup was not adopted: %#v", popupTabs)
	}
	integrationAction(t, page, "close_tab", map[string]any{})
	if err := chrome.RestoreTabs(ctx, []storedTab{{URL: server.URL + "/one"}, {URL: server.URL + "/two"}}, 1); err != nil {
		t.Fatal(err)
	}
	restored := integrationAction(t, page, "list_tabs", map[string]any{})
	if len(restored["tabs"].([]map[string]any)) != 2 {
		t.Fatalf("restored tabs = %#v", restored)
	}
	integrationAction(t, page, "close_tab", map[string]any{})
	if _, err := page.Execute(ctx, "close_tab", map[string]any{}); err == nil {
		t.Fatal("last tab unexpectedly closed")
	} else {
		requireErrorCode(t, err, "last_tab")
	}
}

func TestServiceHumanTabLifecycle(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprintf(w, "<title>%s</title><h1>%s</h1>", r.URL.Path, r.URL.Path)
	}))
	defer server.Close()
	service, err := NewService(&fakeBus{}, filepath.Join(t.TempDir(), "pages.json"), manager, func(string) StreamController { return &fakeStream{} })
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	created, err := service.CreatePage(context.Background(), server.URL+"/one")
	if err != nil {
		t.Fatal(err)
	}
	pageID := stringField(created, "page_id")
	watchTestPage(t, service, pageID, "human-tabs", nil)
	if _, err := service.HumanControl(pageID, "human-tabs", false); err != nil {
		t.Fatal(err)
	}
	opened, err := service.HumanTab(context.Background(), pageID, "human-tabs", "new_tab", map[string]any{"url": server.URL + "/two"})
	if err != nil || len(opened["tabs"].([]map[string]any)) != 2 {
		t.Fatalf("human new_tab = %#v, %v", opened, err)
	}
	closed, err := service.HumanTab(context.Background(), pageID, "human-tabs", "close_tab", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	remaining := closed["tabs"].([]map[string]any)
	if len(remaining) != 1 || remaining[0]["active"] != true || !strings.HasSuffix(stringField(remaining[0], "url"), "/one") {
		t.Fatalf("closing active tab did not activate the remaining tab: %#v", closed)
	}
	listed, err := service.ListTabs(context.Background(), pageID)
	if err != nil || len(listed["tabs"].([]map[string]any)) != 1 {
		t.Fatalf("human tab list = %#v, %v", listed, err)
	}
}

func TestChromeFileUploadAndDownload(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_files", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	uploadPath := filepath.Join(t.TempDir(), "upload.txt")
	if err := os.WriteFile(uploadPath, []byte("upload fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := integrationSnapshot(t, page)
	fileInput := ""
	for _, raw := range snapshot["elements"].([]any) {
		element := raw.(map[string]any)
		if stringField(element, "input_type") == "file" {
			fileInput = stringField(element, "id")
		}
	}
	payload := integrationElementPayload(snapshot, fileInput)
	payload["paths"] = []string{uploadPath}
	integrationAction(t, page, "upload", payload)
	result := integrationAction(t, page, "evaluate", map[string]any{"expression": `document.querySelector('input[type=file]').files[0]?.name`})
	if result["value"] != "upload.txt" {
		t.Fatalf("uploaded file = %#v", result)
	}

	integrationAction(t, page, "click", integrationElementPayload(snapshot, integrationElement(t, snapshot, "Download fixture")))
	var downloadID string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		result = integrationAction(t, page, "downloads", map[string]any{})
		for _, download := range result["downloads"].([]map[string]any) {
			if stringField(download, "state") == "completed" {
				downloadID = stringField(download, "id")
			}
		}
		if downloadID != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if downloadID == "" {
		t.Fatalf("download records = %#v", result)
	}
	result = integrationAction(t, page, "wait", map[string]any{"download_id": downloadID})
	data, err := os.ReadFile(stringField(result, "path"))
	if err != nil || string(data) != "downloaded fixture content\n" {
		t.Fatalf("downloaded content = %q, %v", data, err)
	}
}

func TestChromeEvaluationAndScreenshot(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := browserFixtureServer(t)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_visual", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	result := integrationAction(t, page, "evaluate", map[string]any{"expression": `({answer:42,items:[1,2]})`})
	value := result["value"].(map[string]any)
	if value["answer"] != float64(42) || result["value_type"] != "object" {
		t.Fatalf("evaluation result = %#v", result)
	}
	result = integrationAction(t, page, "evaluate", map[string]any{"expression": `Promise.resolve(21*2)`})
	if result["value"] != float64(42) {
		t.Fatalf("promise result = %#v", result)
	}
	if _, err := page.Execute(ctx, "evaluate", map[string]any{"expression": `throw new Error("fixture failure")`}); err == nil {
		t.Fatal("JavaScript exception unexpectedly succeeded")
	} else {
		requireErrorCode(t, err, "evaluation_error")
	}
	for _, format := range []string{"png", "jpeg"} {
		result = integrationAction(t, page, "screenshot", map[string]any{"format": format, "full_page": true})
		if stringField(result, "data") == "" || intField(result, "width") <= 0 || intField(result, "height") <= 720 {
			t.Fatalf("screenshot result = %#v", result)
		}
		path := stringField(result, "path")
		if !strings.HasPrefix(path, manager.config.ProfileDir+string(os.PathSeparator)) {
			t.Fatalf("screenshot escaped profile: %q", path)
		}
		if info, err := os.Stat(path); err != nil || info.Size() == 0 {
			t.Fatalf("screenshot file = %v, %v", info, err)
		}
	}
}

func TestChromeNavigationAndWaits(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/one":
			_, _ = fmt.Fprint(w, "<title>Page one</title><h1>Page one</h1>")
		case "/two":
			_, _ = fmt.Fprint(w, "<title>Page two</title><h1>Page two</h1>")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_navigation", server.URL+"/one", defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	defer page.Close(context.Background())
	if _, err := page.Execute(ctx, "navigate", map[string]any{"url": server.URL + "/two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "wait", map[string]any{"text": "Page two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "go_back", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "wait", map[string]any{"text": "Page one"}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "go_forward", map[string]any{}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "wait", map[string]any{"url_contains": "/two", "ready_state": "complete"}); err == nil {
		t.Fatal("multiple wait predicates unexpectedly succeeded")
	}
	if _, err := page.Execute(ctx, "wait", map[string]any{"url_contains": "/two"}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "reload", map[string]any{"ignore_cache": true}); err != nil {
		t.Fatal(err)
	}
	if _, err := page.Execute(ctx, "wait", map[string]any{"ready_state": "complete"}); err != nil {
		t.Fatal(err)
	}
}

func TestChromeEventDrain(t *testing.T) {
	manager := newIntegrationChrome(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = fmt.Fprint(w, "<title>Integration fixture</title><h1>Ready</h1>")
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	page, err := manager.OpenPage(ctx, "pg_integration", server.URL, defaultViewport())
	if err != nil {
		t.Fatal(err)
	}
	url, title, err := page.Metadata(ctx)
	if err != nil || url != server.URL+"/" || title != "Integration fixture" {
		t.Fatalf("metadata = %q %q, %v", url, title, err)
	}
	if err := page.Close(ctx); err != nil {
		t.Fatal(err)
	}
}
