package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeAndroid struct {
	devices    []ADBDevice
	viewport   Viewport
	actions    []string
	xml        []byte
	screenshot []byte
	keyStarted chan struct{}
	keyBlock   chan struct{}
}

func (f *fakeAndroid) Devices(context.Context) ([]ADBDevice, error) { return f.devices, nil }
func (f *fakeAndroid) DisplaySize(context.Context, string) (Viewport, error) {
	if f.viewport.Width == 0 {
		f.viewport = Viewport{Width: 1080, Height: 2400}
	}
	return f.viewport, nil
}
func (f *fakeAndroid) Tap(_ context.Context, serial string, x, y int) error {
	f.actions = append(f.actions, "tap:"+serial+":"+intString(x)+","+intString(y))
	return nil
}
func (f *fakeAndroid) Swipe(_ context.Context, serial string, x, y, endX, endY, duration int) error {
	f.actions = append(f.actions, "swipe:"+intString(x)+","+intString(y)+":"+intString(endX)+","+intString(endY))
	return nil
}
func (f *fakeAndroid) Key(ctx context.Context, _ string, key string) error {
	if f.keyStarted != nil {
		close(f.keyStarted)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-f.keyBlock:
		}
	}
	f.actions = append(f.actions, "key:"+key)
	return nil
}
func (f *fakeAndroid) Text(_ context.Context, _ string, text string) error {
	f.actions = append(f.actions, "text:"+text)
	return nil
}
func (f *fakeAndroid) Launch(_ context.Context, _ string, name string) error {
	f.actions = append(f.actions, "launch:"+name)
	return nil
}
func (f *fakeAndroid) OpenLink(_ context.Context, _ string, url string) error {
	f.actions = append(f.actions, "url:"+url)
	return nil
}
func (f *fakeAndroid) Apps(context.Context, string) ([]string, error) {
	return []string{"com.example.app"}, nil
}
func (f *fakeAndroid) SnapshotXML(context.Context, string) ([]byte, error) { return f.xml, nil }
func (f *fakeAndroid) Screenshot(context.Context, string) ([]byte, error)  { return f.screenshot, nil }
func (f *fakeAndroid) Notifications(context.Context, string) error {
	f.actions = append(f.actions, "notifications")
	return nil
}

func intString(value int) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits [20]byte
	index := len(digits)
	for value > 0 {
		index--
		digits[index] = byte('0' + value%10)
		value /= 10
	}
	if negative {
		index--
		digits[index] = '-'
	}
	return string(digits[index:])
}

type fakeStream struct {
	running bool
	ensures int
	stops   int
}

func (f *fakeStream) Ensure(VideoSettings, Viewport) error { f.running = true; f.ensures++; return nil }
func (f *fakeStream) Stop()                                { f.running = false; f.stops++ }
func (f *fakeStream) Status() (bool, string)               { return f.running, "" }
func (f *fakeStream) Ticket() (*mediaTicket, error) {
	if !f.running {
		return nil, errors.New("stopped")
	}
	return &mediaTicket{StreamName: "device", Ticket: "ticket", ExpiresAt: time.Now().Add(time.Minute)}, nil
}

const testHierarchy = `<hierarchy rotation="0"><node index="0" text="" resource-id="" class="android.widget.FrameLayout" package="com.example" content-desc="" checkable="false" checked="false" clickable="false" enabled="true" focusable="false" focused="false" scrollable="false" long-clickable="false" password="false" selected="false" bounds="[0,0][1080,2400]"><node index="0" text="Login" resource-id="com.example:id/login" class="android.widget.Button" package="com.example" content-desc="Sign in" checkable="false" checked="false" clickable="true" enabled="true" focusable="false" focused="false" scrollable="false" long-clickable="false" password="false" selected="false" bounds="[10,20][110,120]"/><node index="1" text="" resource-id="com.example:id/password" class="android.widget.EditText" package="com.example" content-desc="Password" checkable="false" checked="false" clickable="true" enabled="true" focusable="true" focused="false" scrollable="false" long-clickable="false" password="true" selected="false" bounds="[10,140][500,220]"/></node></hierarchy>`

func newTestService(t *testing.T) (*Service, *fakeAndroid, *fakeStream) {
	t.Helper()
	android := &fakeAndroid{devices: []ADBDevice{{Serial: "serial-1", State: "device", Model: "Test_Phone"}}, xml: []byte(testHierarchy), screenshot: []byte("\x89PNG\r\n\x1a\nfake")}
	stream := &fakeStream{}
	service, err := NewService(nil, filepath.Join(t.TempDir(), "devices.json"), android, func(string, string) streamController { return stream })
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SetManaged(testDeviceID(), true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	return service, android, stream
}

func testDeviceID() string { return deviceID("serial-1") }

func requireAgent(t *testing.T, service *Service) string {
	t.Helper()
	result, err := service.Require(testDeviceID(), "")
	if err != nil {
		t.Fatal(err)
	}
	return result["lease_id"].(string)
}

func TestFixedDeviceBecomesOfflineWithoutDeletion(t *testing.T) {
	service, android, stream := newTestService(t)
	id := testDeviceID()
	if _, err := service.Watch(context.Background(), id, "viewer", nil); err != nil {
		t.Fatal(err)
	}
	android.devices = nil
	if err := service.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	state := service.State()
	devices := state["devices"].([]map[string]any)
	if len(devices) != 1 || devices[0]["device_id"] != id || devices[0]["online"] != false {
		t.Fatalf("fixed device not preserved offline: %+v", devices)
	}
	if stream.stops == 0 {
		t.Fatal("offline device stream was not stopped")
	}
	if _, err := service.Require(id, ""); err == nil {
		t.Fatal("offline device accepted a lease")
	}
}

func TestHumanTakeoverInvalidatesAgentAndDoesNotQueueAction(t *testing.T) {
	service, android, _ := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	if _, err := service.HumanControl(id, "human", false); err == nil {
		t.Fatal("human acquired without explicit takeover")
	}
	if _, err := service.HumanControl(id, "human", true); err != nil {
		t.Fatal(err)
	}
	before := len(android.actions)
	_, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "key", "key": "home"})
	if err == nil || !strings.Contains(err.Error(), "human controls") {
		t.Fatalf("old Agent action error = %v", err)
	}
	if len(android.actions) != before {
		t.Fatal("old Agent action reached Android after takeover")
	}
	if _, err := service.Require(id, ""); err == nil {
		t.Fatal("Agent acquired while human remains active")
	}
	if _, err := service.HumanAction(context.Background(), id, "human", map[string]any{"action": "tap", "x": 0.5, "y": 0.5}); err != nil {
		t.Fatal(err)
	}
	if got := android.actions[len(android.actions)-1]; got != "tap:serial-1:540,1200" {
		t.Fatalf("normalized tap = %q", got)
	}
	service.Unwatch(id, "human")
	if _, err := service.Require(id, ""); err != nil {
		t.Fatalf("Agent did not acquire after human unwatch: %v", err)
	}
}

func TestHumanTakeoverCancelsInFlightAgentAction(t *testing.T) {
	service, android, _ := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	android.keyStarted = make(chan struct{})
	android.keyBlock = make(chan struct{})
	result := make(chan error, 1)
	go func() {
		_, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "key", "key": "power"})
		result <- err
	}()
	select {
	case <-android.keyStarted:
	case <-time.After(time.Second):
		t.Fatal("Agent action did not reach the blocking Android call")
	}
	if _, err := service.HumanControl(id, "human", true); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "human takeover cancelled") {
			t.Fatalf("in-flight Agent action error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("human takeover did not cancel the in-flight Agent action")
	}
	if len(android.actions) != 0 {
		t.Fatalf("cancelled Agent action reached Android: %+v", android.actions)
	}
}

func TestAgentRenewalPreservesOperationContext(t *testing.T) {
	service, _, _ := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	service.mu.Lock()
	before := service.devices[id].AgentContext
	service.mu.Unlock()
	if _, err := service.Require(id, lease); err != nil {
		t.Fatal(err)
	}
	service.mu.Lock()
	after := service.devices[id].AgentContext
	service.mu.Unlock()
	if before == nil || before != after {
		t.Fatal("same-lease renewal cancelled the Agent operation context")
	}
}

func TestSnapshotReferencesAndSensitiveInput(t *testing.T) {
	service, android, _ := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	snapshot, err := service.Snapshot(context.Background(), id, lease, nil)
	if err != nil {
		t.Fatal(err)
	}
	snapshotID := snapshot["snapshot_id"].(string)
	elements := snapshot["elements"].([]UIElement)
	if len(elements) != 2 || elements[0].ID != "e1" {
		t.Fatalf("snapshot elements = %+v", elements)
	}
	if _, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "tap", "snapshot_id": "wrong", "element_id": "e1"}); err == nil {
		t.Fatal("stale snapshot was accepted")
	}
	if _, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "tap", "snapshot_id": snapshotID, "element_id": "e1"}); err != nil {
		t.Fatal(err)
	}
	if got := android.actions[len(android.actions)-1]; got != "tap:serial-1:60,70" {
		t.Fatalf("element tap = %q", got)
	}
	if _, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "tap", "snapshot_id": snapshotID, "element_id": "e1"}); err == nil {
		t.Fatal("action did not invalidate snapshot")
	}
	fresh, err := service.Snapshot(context.Background(), id, lease, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := len(android.actions)
	_, err = service.AgentAction(context.Background(), id, lease, map[string]any{"action": "type", "snapshot_id": fresh["snapshot_id"], "element_id": "e2", "text": "secret"})
	if err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("password input error = %v", err)
	}
	if len(android.actions) != before {
		t.Fatal("password input reached Android")
	}
}

func TestWatchLifecycleKeepsAgentLease(t *testing.T) {
	service, _, stream := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	if _, err := service.Watch(context.Background(), id, "one", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Watch(context.Background(), id, "two", nil); err != nil {
		t.Fatal(err)
	}
	service.Unwatch(id, "one")
	if stream.stops != 0 {
		t.Fatal("last remaining viewer was stopped early")
	}
	service.Unwatch(id, "two")
	if stream.stops == 0 {
		t.Fatal("last viewer did not stop stream")
	}
	status, err := service.DeviceStatus(id)
	if err != nil || status["control_owner"] != "agent" {
		t.Fatalf("watch lifecycle changed Agent lease: %+v, %v", status, err)
	}
	if err := service.Release(id, lease); err != nil {
		t.Fatal(err)
	}
}

func TestNewlyDiscoveredDeviceRequiresExplicitManagement(t *testing.T) {
	android := &fakeAndroid{devices: []ADBDevice{{Serial: "serial-1", State: "device", Model: "Test_Phone"}}}
	service, err := NewService(nil, filepath.Join(t.TempDir(), "devices.json"), android, func(string, string) streamController { return &fakeStream{} })
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	id := testDeviceID()
	if _, err := service.Require(id, ""); err == nil || !strings.Contains(err.Error(), "enable management") {
		t.Fatalf("unmanaged device acquired Agent control: %v", err)
	}
	if err := service.SetManaged(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Require(id, ""); err != nil {
		t.Fatalf("managed device rejected Agent control: %v", err)
	}
}

func TestLeavingManagementCleansWatchersLeasesAndStream(t *testing.T) {
	service, _, stream := newTestService(t)
	id := testDeviceID()
	lease := requireAgent(t, service)
	if _, err := service.Watch(context.Background(), id, "viewer", nil); err != nil {
		t.Fatal(err)
	}
	before := stream.stops
	if err := service.SetManaged(id, false); err != nil {
		t.Fatal(err)
	}
	status, err := service.DeviceStatus(id)
	if err != nil {
		t.Fatal(err)
	}
	if status["managed"] != false || status["watchers"] != 0 || status["control_owner"] != "" {
		t.Fatalf("management cleanup state = %+v", status)
	}
	if stream.stops <= before {
		t.Fatal("leaving management did not stop the stream")
	}
	if _, err := service.AgentAction(context.Background(), id, lease, map[string]any{"action": "key", "key": "home"}); err == nil || !strings.Contains(err.Error(), "enable management") {
		t.Fatalf("unmanaged stale Agent action error = %v", err)
	}
	if err := service.SetManaged(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Require(id, ""); err != nil {
		t.Fatalf("re-enabled device did not accept a fresh lease: %v", err)
	}
}
