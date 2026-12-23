package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"viewer/sdk/go/busclient"
)

const stateChannel = "viewer.phone:_:state"

type Android interface {
	Devices(context.Context) ([]ADBDevice, error)
	DisplaySize(context.Context, string) (Viewport, error)
	Tap(context.Context, string, int, int) error
	Swipe(context.Context, string, int, int, int, int, int) error
	Key(context.Context, string, string) error
	Text(context.Context, string, string) error
	Launch(context.Context, string, string) error
	OpenLink(context.Context, string, string) error
	Apps(context.Context, string) ([]string, error)
	SnapshotXML(context.Context, string) ([]byte, error)
	Screenshot(context.Context, string) ([]byte, error)
	Notifications(context.Context, string) error
}

type streamController interface {
	Ensure(VideoSettings, Viewport) error
	Stop()
	Status() (bool, string)
	Ticket() (*mediaTicket, error)
}

type Lease struct {
	ID        string    `json:"lease_id"`
	Owner     string    `json:"owner"`
	ViewerID  string    `json:"viewer_id,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Device struct {
	ID           string
	Serial       string
	Name         string
	Model        string
	Managed      bool
	Online       bool
	State        string
	Watchers     map[string]struct{}
	Stream       streamController
	Lease        *Lease
	Snapshot     *PhoneSnapshot
	Viewport     Viewport
	Video        VideoSettings
	AgentContext context.Context
	AgentCancel  context.CancelFunc
}

type persistedDevice struct {
	ID      string        `json:"id"`
	Serial  string        `json:"serial"`
	Name    string        `json:"name"`
	Model   string        `json:"model"`
	Managed *bool         `json:"managed,omitempty"`
	Video   VideoSettings `json:"video"`
}

type persistedState struct {
	Devices []persistedDevice `json:"devices"`
}

type Service struct {
	mu            sync.Mutex
	bus           *busclient.Client
	android       Android
	statePath     string
	devices       map[string]*Device
	streamFactory func(string, string) streamController
	backendError  string
	closed        bool
}

func NewService(bus *busclient.Client, statePath string, android Android, streamFactory func(string, string) streamController) (*Service, error) {
	service := &Service{bus: bus, android: android, statePath: statePath, devices: map[string]*Device{}, streamFactory: streamFactory}
	if data, err := os.ReadFile(statePath); err == nil {
		var saved persistedState
		if err := json.Unmarshal(data, &saved); err != nil {
			return nil, errorf("state_invalid", "could not decode phone state: %v", err)
		}
		for _, item := range saved.Devices {
			if item.Serial == "" {
				continue
			}
			id := deviceID(item.Serial)
			video := item.Video
			if video.MaxSize == 0 {
				video = normalizedVideo(nil)
			}
			managed := item.Managed == nil || *item.Managed
			service.devices[id] = &Device{ID: id, Serial: item.Serial, Name: item.Name, Model: item.Model, Managed: managed, Video: video, Watchers: map[string]struct{}{}, Stream: streamFactory(id, item.Serial)}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_ = service.Refresh(ctx)
	return service, nil
}

func (s *Service) Refresh(ctx context.Context) error {
	devices, err := s.android.Devices(ctx)
	s.mu.Lock()
	if err != nil {
		s.backendError = err.Error()
		s.mu.Unlock()
		s.publishState()
		return err
	}
	s.backendError = ""
	seen := map[string]bool{}
	var stopped []streamController
	for _, found := range devices {
		id := deviceID(found.Serial)
		seen[id] = true
		device := s.devices[id]
		if device == nil {
			name := strings.ReplaceAll(found.Model, "_", " ")
			if name == "" {
				name = found.Serial
			}
			device = &Device{ID: id, Serial: found.Serial, Name: name, Video: normalizedVideo(nil), Watchers: map[string]struct{}{}, Stream: s.streamFactory(id, found.Serial)}
			s.devices[id] = device
		}
		device.Model = found.Model
		device.Online = found.State == "device"
		device.State = found.State
		if !device.Online {
			device.Lease = nil
			cancelAgentLocked(device)
			device.Snapshot = nil
			if device.Stream != nil {
				stopped = append(stopped, device.Stream)
			}
		}
	}
	for id, device := range s.devices {
		if seen[id] {
			continue
		}
		device.Online = false
		device.State = "offline"
		device.Lease = nil
		cancelAgentLocked(device)
		device.Snapshot = nil
		if device.Stream != nil {
			stopped = append(stopped, device.Stream)
		}
	}
	saved := s.persistedLocked()
	s.mu.Unlock()
	for _, stream := range stopped {
		stream.Stop()
	}
	_ = atomicSave(s.statePath, saved)
	s.publishState()
	return nil
}

func cancelAgentLocked(device *Device) {
	if device.AgentCancel != nil {
		device.AgentCancel()
	}
	device.AgentCancel = nil
	device.AgentContext = nil
}

func (s *Service) persistedLocked() persistedState {
	saved := persistedState{}
	for _, device := range s.devices {
		managed := device.Managed
		saved.Devices = append(saved.Devices, persistedDevice{ID: device.ID, Serial: device.Serial, Name: device.Name, Model: device.Model, Managed: &managed, Video: device.Video})
	}
	sort.Slice(saved.Devices, func(i, j int) bool { return saved.Devices[i].ID < saved.Devices[j].ID })
	return saved
}

func (s *Service) get(id string) *Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.devices[id]
}

func (s *Service) onlineDevice(id string) (*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	device := s.devices[id]
	if device == nil {
		return nil, errorf("device_not_found", "unknown phone device %q", id)
	}
	if !device.Managed {
		return nil, errorf("device_not_managed", "enable management for this phone in Phone settings")
	}
	if !device.Online {
		return nil, errorf("device_offline", "phone is offline or unauthorized")
	}
	return device, nil
}

func deviceState(device *Device) map[string]any {
	running, streamError := false, ""
	if device.Stream != nil {
		running, streamError = device.Stream.Status()
	}
	controlOwner := ""
	if !leaseExpired(device.Lease, time.Now()) {
		controlOwner = device.Lease.Owner
	}
	return map[string]any{
		"device_id": device.ID, "serial": device.Serial, "name": device.Name, "model": device.Model,
		"managed": device.Managed, "online": device.Online, "state": device.State, "watchers": len(device.Watchers),
		"control_owner": controlOwner, "busy": controlOwner != "", "video": device.Video,
		"viewport": device.Viewport, "stream_running": running, "stream_error": streamError,
		"snapshot_id": func() string {
			if device.Snapshot != nil {
				return device.Snapshot.ID
			}
			return ""
		}(),
	}
}

func (s *Service) State() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	devices := []map[string]any{}
	for _, device := range s.devices {
		devices = append(devices, deviceState(device))
	}
	sort.Slice(devices, func(i, j int) bool { return devices[i]["name"].(string) < devices[j]["name"].(string) })
	return map[string]any{"backend": "adb-screenrecord", "devices": devices, "error": s.backendError}
}

func (s *Service) DeviceStatus(deviceID string) (map[string]any, error) {
	device := s.get(deviceID)
	if device == nil {
		return nil, errorf("device_not_found", "unknown phone device %q", deviceID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return deviceState(device), nil
}

func (s *Service) SetManaged(id string, managed bool) error {
	s.mu.Lock()
	device := s.devices[id]
	if device == nil {
		s.mu.Unlock()
		return errorf("device_not_found", "unknown phone device %q", id)
	}
	if managed && !device.Online {
		s.mu.Unlock()
		return errorf("device_offline", "connect and authorize the phone before enabling management")
	}
	stream := s.setManagedLocked(device, "", managed)
	saved := s.persistedLocked()
	s.mu.Unlock()
	if stream != nil {
		stream.Stop()
	}
	_ = atomicSave(s.statePath, saved)
	s.publishState()
	return nil
}

// ManageSerial lets the AVD lifecycle expose a starting device before ADB is ready.
func (s *Service) ManageSerial(serial, name string, managed bool) error {
	if serial == "" {
		return errorf("invalid_request", "serial is required")
	}
	id := deviceID(serial)
	s.mu.Lock()
	device := s.devices[id]
	if device == nil {
		if !managed {
			s.mu.Unlock()
			return nil
		}
		device = &Device{ID: id, Serial: serial, Name: name, State: "offline", Video: normalizedVideo(nil), Watchers: map[string]struct{}{}, Stream: s.streamFactory(id, serial)}
		s.devices[id] = device
	}
	stream := s.setManagedLocked(device, name, managed)
	saved := s.persistedLocked()
	s.mu.Unlock()
	if stream != nil {
		stream.Stop()
	}
	_ = atomicSave(s.statePath, saved)
	s.publishState()
	return nil
}

func (s *Service) setManagedLocked(device *Device, name string, managed bool) streamController {
	device.Managed = managed
	if managed && name != "" {
		device.Name = name
	}
	if managed {
		return nil
	}
	device.Lease = nil
	device.Watchers = map[string]struct{}{}
	device.Snapshot = nil
	cancelAgentLocked(device)
	return device.Stream
}

func (s *Service) PruneUnmanagedEmulators(validSerials map[string]bool) {
	s.mu.Lock()
	changed := false
	streams := []streamController{}
	for id, device := range s.devices {
		if !strings.HasPrefix(device.Serial, "emulator-") || device.Managed || validSerials[device.Serial] {
			continue
		}
		cancelAgentLocked(device)
		if device.Stream != nil {
			streams = append(streams, device.Stream)
		}
		delete(s.devices, id)
		changed = true
	}
	if !changed {
		s.mu.Unlock()
		return
	}
	saved := s.persistedLocked()
	s.mu.Unlock()
	for _, stream := range streams {
		stream.Stop()
	}
	_ = atomicSave(s.statePath, saved)
	s.publishState()
}

func (s *Service) DeviceApps(ctx context.Context, deviceID string) (map[string]any, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	apps, err := s.android.Apps(ctx, device.Serial)
	if err != nil {
		return nil, err
	}
	return map[string]any{"device_id": deviceID, "apps": apps}, nil
}

func (s *Service) publishState() {
	if s.bus == nil {
		return
	}
	state := s.State()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.bus.Set(ctx, stateChannel, state)
}

func (s *Service) Watch(ctx context.Context, deviceID, viewerID string, value map[string]any) (map[string]any, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	if viewerID == "" {
		return nil, errorf("invalid_request", "viewer_id is required")
	}
	restart, _ := value["restart"].(bool)
	if restart {
		device.Stream.Stop()
	}
	viewport, err := s.android.DisplaySize(ctx, device.Serial)
	if err != nil {
		return nil, err
	}
	video := normalizedVideo(value)
	s.mu.Lock()
	device.Viewport = viewport
	device.Video = video
	s.mu.Unlock()
	if err := device.Stream.Ensure(video, viewport); err != nil {
		return nil, err
	}
	ticket, err := device.Stream.Ticket()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	device.Watchers[viewerID] = struct{}{}
	saved := s.persistedLocked()
	s.mu.Unlock()
	_ = atomicSave(s.statePath, saved)
	s.publishState()
	return map[string]any{"device_id": deviceID, "stream_name": ticket.StreamName, "ticket": ticket.Ticket, "expires_at": ticket.ExpiresAt, "viewport": viewport, "video": video}, nil
}

func (s *Service) Unwatch(deviceID, viewerID string) {
	s.mu.Lock()
	device := s.devices[deviceID]
	if device == nil {
		s.mu.Unlock()
		return
	}
	delete(device.Watchers, viewerID)
	stop := len(device.Watchers) == 0
	if device.Lease != nil && device.Lease.Owner == "human" && device.Lease.ViewerID == viewerID {
		device.Lease = nil
		cancelAgentLocked(device)
		device.Snapshot = nil
	}
	s.mu.Unlock()
	if stop {
		device.Stream.Stop()
	}
	s.publishState()
}

func (s *Service) HumanControl(deviceID, viewerID string, takeover bool) (map[string]any, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	if viewerID == "" {
		return nil, errorf("invalid_request", "viewer_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !leaseExpired(device.Lease, now) {
		sameHuman := device.Lease.Owner == "human" && device.Lease.ViewerID == viewerID
		if !sameHuman && !takeover {
			if device.Lease.Owner == "human" {
				return nil, errorf("device_busy", "another human viewer controls this phone")
			}
			return nil, errorf("device_busy", "Agent controls this phone; explicit takeover is required")
		}
	}
	leaseID, err := randomToken("hl_", 12)
	if err != nil {
		return nil, err
	}
	cancelAgentLocked(device)
	device.Lease = &Lease{ID: leaseID, Owner: "human", ViewerID: viewerID, ExpiresAt: now.Add(60 * time.Second)}
	device.Snapshot = nil
	go s.publishState()
	return map[string]any{"device_id": deviceID, "lease_id": leaseID, "control_owner": "human", "expires_at": device.Lease.ExpiresAt}, nil
}

func (s *Service) Require(deviceID, leaseID string) (map[string]any, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	renewing := false
	if !leaseExpired(device.Lease, now) {
		if device.Lease.Owner == "human" {
			return nil, errorf("human_in_control", "human controls this phone; wait for handoff")
		}
		if device.Lease.ID != leaseID || leaseID == "" {
			return nil, errorf("device_busy", "another Agent lease controls this phone")
		}
		renewing = true
	} else {
		var err error
		leaseID, err = randomToken("al_", 12)
		if err != nil {
			return nil, err
		}
	}
	if !renewing || device.AgentContext == nil {
		cancelAgentLocked(device)
		device.AgentContext, device.AgentCancel = context.WithCancel(context.Background())
	}
	device.Lease = &Lease{ID: leaseID, Owner: "agent", ExpiresAt: now.Add(10 * time.Minute)}
	device.Snapshot = nil
	go s.publishState()
	return map[string]any{"device_id": deviceID, "lease_id": leaseID, "control_owner": "agent", "expires_at": device.Lease.ExpiresAt}, nil
}

func (s *Service) Release(deviceID, leaseID string) error {
	device := s.get(deviceID)
	if device == nil {
		return errorf("device_not_found", "unknown phone device %q", deviceID)
	}
	s.mu.Lock()
	if device.Lease == nil || device.Lease.Owner != "agent" || device.Lease.ID != leaseID {
		s.mu.Unlock()
		return errorf("invalid_lease", "Agent lease is no longer valid")
	}
	device.Lease = nil
	cancelAgentLocked(device)
	device.Snapshot = nil
	s.mu.Unlock()
	s.publishState()
	return nil
}

func (s *Service) ForceRelease(deviceID string) error {
	device := s.get(deviceID)
	if device == nil {
		return errorf("device_not_found", "unknown phone device %q", deviceID)
	}
	s.mu.Lock()
	device.Lease = nil
	cancelAgentLocked(device)
	device.Snapshot = nil
	s.mu.Unlock()
	s.publishState()
	return nil
}

func (s *Service) agentDevice(deviceID, leaseID string) (*Device, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !leaseExpired(device.Lease, time.Now()) && device.Lease.Owner == "human" {
		return nil, errorf("human_in_control", "human controls this phone; stop and request handoff")
	}
	if device.Lease == nil || device.Lease.Owner != "agent" || device.Lease.ID != leaseID {
		return nil, errorf("invalid_lease", "Agent lease is invalid; call phone_require again")
	}
	return device, nil
}

func (s *Service) beginAgentOperation(parent context.Context, deviceID, leaseID string) (*Device, context.Context, func(), error) {
	device, err := s.agentDevice(deviceID, leaseID)
	if err != nil {
		return nil, nil, nil, err
	}
	s.mu.Lock()
	if device.Lease == nil || device.Lease.Owner != "agent" || device.Lease.ID != leaseID || device.AgentContext == nil {
		s.mu.Unlock()
		return nil, nil, nil, errorf("invalid_lease", "Agent lease changed before the operation started")
	}
	base := device.AgentContext
	s.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(base, cancel)
	finish := func() {
		stop()
		cancel()
	}
	return device, ctx, finish, nil
}

func (s *Service) agentOperationError(device *Device, leaseID string, err error) error {
	if err == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !leaseExpired(device.Lease, time.Now()) && device.Lease.Owner == "human" {
		return errorf("human_in_control", "human takeover cancelled the Agent operation")
	}
	if device.Lease == nil || device.Lease.Owner != "agent" || device.Lease.ID != leaseID {
		return errorf("invalid_lease", "Agent lease changed during the operation")
	}
	return err
}

func (s *Service) humanDevice(deviceID, viewerID string) (*Device, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if leaseExpired(device.Lease, time.Now()) || device.Lease.Owner != "human" || device.Lease.ViewerID != viewerID {
		return nil, errorf("invalid_lease", "human control is not active")
	}
	device.Lease.ExpiresAt = time.Now().Add(60 * time.Second)
	return device, nil
}

func (s *Service) Snapshot(ctx context.Context, deviceID, leaseID string, value map[string]any) (map[string]any, error) {
	device, operationCtx, finish, err := s.beginAgentOperation(ctx, deviceID, leaseID)
	if err != nil {
		return nil, err
	}
	defer finish()
	viewport, err := s.android.DisplaySize(operationCtx, device.Serial)
	if err != nil {
		return nil, s.agentOperationError(device, leaseID, err)
	}
	data, err := s.android.SnapshotXML(operationCtx, device.Serial)
	if err != nil {
		return nil, s.agentOperationError(device, leaseID, err)
	}
	root, err := parseHierarchy(data)
	if err != nil {
		return nil, err
	}
	snapshotID, err := randomToken("sn_", 10)
	if err != nil {
		return nil, err
	}
	snapshot := buildSnapshot(snapshotID, deviceID, root, viewport, intField(value, "max_elements"), intField(value, "max_chars"))
	s.mu.Lock()
	if device.Lease == nil || device.Lease.Owner != "agent" || device.Lease.ID != leaseID {
		s.mu.Unlock()
		return nil, s.agentOperationError(device, leaseID, errorf("invalid_lease", "control changed while taking snapshot"))
	}
	device.Viewport = viewport
	device.Snapshot = snapshot
	s.mu.Unlock()
	return snapshot.compact(), nil
}

func directionGesture(viewport Viewport, direction string) (int, int, int, int, error) {
	x, y := viewport.Width/2, viewport.Height/2
	dx, dy := viewport.Width/3, viewport.Height/3
	switch direction {
	case "up":
		return x, y + dy/2, x, y - dy/2, nil
	case "down":
		return x, y - dy/2, x, y + dy/2, nil
	case "left":
		return x + dx/2, y, x - dx/2, y, nil
	case "right":
		return x - dx/2, y, x + dx/2, y, nil
	default:
		return 0, 0, 0, 0, errorf("invalid_direction", "direction must be up, down, left or right")
	}
}

func normalizedCoordinate(value map[string]any, key string, extent int) (int, error) {
	number, ok := numberValue(value[key])
	if !ok || number < 0 || number > 1 {
		return 0, errorf("invalid_coordinate", "%s must be normalized between 0 and 1", key)
	}
	return min(max(int(number*float64(extent)), 0), extent-1), nil
}

func (s *Service) HumanAction(ctx context.Context, deviceID, viewerID string, value map[string]any) (map[string]any, error) {
	device, err := s.humanDevice(deviceID, viewerID)
	if err != nil {
		return nil, err
	}
	action := stringField(value, "action")
	s.mu.Lock()
	viewport := device.Viewport
	s.mu.Unlock()
	if viewport.Width <= 0 || viewport.Height <= 0 {
		viewport, err = s.android.DisplaySize(ctx, device.Serial)
		if err != nil {
			return nil, err
		}
	}
	err = s.perform(ctx, device, viewport, nil, value, true)
	if err != nil {
		return nil, err
	}
	s.invalidate(device)
	return map[string]any{"ok": true, "device_id": deviceID, "action": action}, nil
}

func (s *Service) AgentAction(ctx context.Context, deviceID, leaseID string, value map[string]any) (map[string]any, error) {
	device, operationCtx, finish, err := s.beginAgentOperation(ctx, deviceID, leaseID)
	if err != nil {
		return nil, err
	}
	defer finish()
	s.mu.Lock()
	viewport := device.Viewport
	snapshot := device.Snapshot
	s.mu.Unlock()
	if viewport.Width <= 0 || viewport.Height <= 0 {
		viewport, err = s.android.DisplaySize(operationCtx, device.Serial)
		if err != nil {
			return nil, s.agentOperationError(device, leaseID, err)
		}
	}
	if err := s.perform(operationCtx, device, viewport, snapshot, value, false); err != nil {
		return nil, s.agentOperationError(device, leaseID, err)
	}
	s.invalidateAgent(device, leaseID)
	return map[string]any{"ok": true, "device_id": deviceID, "action": stringField(value, "action"), "snapshot_invalidated": true}, nil
}

func (s *Service) perform(ctx context.Context, device *Device, viewport Viewport, snapshot *PhoneSnapshot, value map[string]any, human bool) error {
	action := stringField(value, "action")
	switch action {
	case "tap":
		x, y := intField(value, "x"), intField(value, "y")
		if !human && stringField(value, "element_id") != "" {
			node, err := snapshot.element(stringField(value, "snapshot_id"), stringField(value, "element_id"))
			if err != nil {
				return err
			}
			x, y = (node.Bounds[0]+node.Bounds[2])/2, (node.Bounds[1]+node.Bounds[3])/2
		} else if human {
			var err error
			x, err = normalizedCoordinate(value, "x", viewport.Width)
			if err != nil {
				return err
			}
			y, err = normalizedCoordinate(value, "y", viewport.Height)
			if err != nil {
				return err
			}
		} else {
			if _, ok := numberValue(value["x"]); !ok {
				return errorf("invalid_coordinate", "tap requires element_id or physical x/y")
			}
			if _, ok := numberValue(value["y"]); !ok {
				return errorf("invalid_coordinate", "tap requires element_id or physical x/y")
			}
		}
		if x < 0 || y < 0 || x >= viewport.Width || y >= viewport.Height {
			return errorf("invalid_coordinate", "tap is outside the current display")
		}
		return s.android.Tap(ctx, device.Serial, x, y)
	case "swipe":
		if direction := stringField(value, "direction"); direction != "" {
			x, y, endX, endY, err := directionGesture(viewport, direction)
			if err != nil {
				return err
			}
			return s.android.Swipe(ctx, device.Serial, x, y, endX, endY, 300)
		}
		x, y, endX, endY := intField(value, "x"), intField(value, "y"), intField(value, "end_x"), intField(value, "end_y")
		if human {
			var err error
			if x, err = normalizedCoordinate(value, "x", viewport.Width); err != nil {
				return err
			}
			if y, err = normalizedCoordinate(value, "y", viewport.Height); err != nil {
				return err
			}
			if endX, err = normalizedCoordinate(value, "end_x", viewport.Width); err != nil {
				return err
			}
			if endY, err = normalizedCoordinate(value, "end_y", viewport.Height); err != nil {
				return err
			}
		} else {
			for _, key := range []string{"x", "y", "end_x", "end_y"} {
				if _, ok := numberValue(value[key]); !ok {
					return errorf("invalid_coordinate", "swipe requires direction or complete physical coordinates")
				}
			}
			if x < 0 || y < 0 || endX < 0 || endY < 0 || x >= viewport.Width || endX >= viewport.Width || y >= viewport.Height || endY >= viewport.Height {
				return errorf("invalid_coordinate", "swipe is outside the current display")
			}
		}
		duration := intField(value, "duration_ms")
		if duration == 0 {
			duration = 300
		}
		duration = min(max(duration, 50), 5000)
		return s.android.Swipe(ctx, device.Serial, x, y, endX, endY, duration)
	case "type":
		if !human {
			node, err := snapshot.element(stringField(value, "snapshot_id"), stringField(value, "element_id"))
			if err != nil {
				return err
			}
			if node.Password {
				return errorf("sensitive_field", "password fields must be filled by the human user")
			}
			if err := s.android.Tap(ctx, device.Serial, (node.Bounds[0]+node.Bounds[2])/2, (node.Bounds[1]+node.Bounds[3])/2); err != nil {
				return err
			}
		}
		return s.android.Text(ctx, device.Serial, stringField(value, "text"))
	case "key":
		return s.android.Key(ctx, device.Serial, stringField(value, "key"))
	case "launch":
		return s.android.Launch(ctx, device.Serial, stringField(value, "package"))
	case "open_link":
		return s.android.OpenLink(ctx, device.Serial, stringField(value, "url"))
	case "notifications":
		return s.android.Notifications(ctx, device.Serial)
	default:
		return errorf("unknown_action", "unsupported phone action %q", action)
	}
}

func (s *Service) invalidate(device *Device) {
	s.mu.Lock()
	device.Snapshot = nil
	s.mu.Unlock()
	s.publishState()
}

func (s *Service) invalidateAgent(device *Device, leaseID string) {
	s.mu.Lock()
	valid := device.Lease != nil && device.Lease.Owner == "agent" && device.Lease.ID == leaseID
	if valid {
		device.Snapshot = nil
	}
	s.mu.Unlock()
	if valid {
		s.publishState()
	}
}

func (s *Service) Apps(ctx context.Context, deviceID, leaseID string) (map[string]any, error) {
	device, operationCtx, finish, err := s.beginAgentOperation(ctx, deviceID, leaseID)
	if err != nil {
		return nil, err
	}
	defer finish()
	apps, err := s.android.Apps(operationCtx, device.Serial)
	if err != nil {
		return nil, s.agentOperationError(device, leaseID, err)
	}
	return map[string]any{"device_id": deviceID, "apps": apps}, nil
}

func (s *Service) captureScreenshot(ctx context.Context, deviceID string) ([]byte, string, error) {
	device, err := s.onlineDevice(deviceID)
	if err != nil {
		return nil, "", err
	}
	data, err := s.android.Screenshot(ctx, device.Serial)
	if err != nil {
		return nil, "", err
	}
	directory := filepath.Join(filepath.Dir(s.statePath), "screenshots")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, "", errorf("screenshot_failed", "could not create screenshot directory: %v", err)
	}
	path := filepath.Join(directory, deviceID+"-"+time.Now().UTC().Format("20060102T150405.000000000Z")+".png")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, "", errorf("screenshot_failed", "could not save screenshot: %v", err)
	}
	return data, path, nil
}

func (s *Service) Screenshot(ctx context.Context, deviceID string) (map[string]any, error) {
	_, path, err := s.captureScreenshot(ctx, deviceID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"device_id": deviceID, "mime_type": "image/png", "path": path}, nil
}

func (s *Service) AgentScreenshot(ctx context.Context, deviceID, leaseID string) (map[string]any, error) {
	device, operationCtx, finish, err := s.beginAgentOperation(ctx, deviceID, leaseID)
	if err != nil {
		return nil, err
	}
	defer finish()
	data, path, err := s.captureScreenshot(operationCtx, deviceID)
	if err != nil {
		return nil, s.agentOperationError(device, leaseID, err)
	}
	return map[string]any{"device_id": deviceID, "mime_type": "image/png", "path": path, "data_base64": base64.StdEncoding.EncodeToString(data)}, nil
}

func (s *Service) WaitText(ctx context.Context, deviceID, leaseID, text string, timeoutMS int) (map[string]any, error) {
	if text == "" {
		return nil, errorf("invalid_request", "text is required")
	}
	device, operationCtx, finish, err := s.beginAgentOperation(ctx, deviceID, leaseID)
	if err != nil {
		return nil, err
	}
	defer finish()
	timeoutValue := timeoutMS
	if timeoutValue == 0 {
		timeoutValue = 10000
	}
	timeout := time.Duration(min(max(timeoutValue, 100), 30000)) * time.Millisecond
	deadline := time.Now().Add(timeout)
	for {
		snapshot, err := s.Snapshot(operationCtx, deviceID, leaseID, map[string]any{"max_elements": 1, "max_chars": 50000})
		if err != nil {
			return nil, err
		}
		if strings.Contains(snapshot["text"].(string), text) {
			return map[string]any{"found": true, "text": text, "snapshot_id": snapshot["snapshot_id"]}, nil
		}
		if time.Now().After(deadline) {
			return map[string]any{"found": false, "text": text, "timed_out": true}, nil
		}
		select {
		case <-operationCtx.Done():
			return nil, s.agentOperationError(device, leaseID, operationCtx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (s *Service) Maintain() {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	_ = s.Refresh(ctx)
	s.mu.Lock()
	now := time.Now()
	changed := false
	for _, device := range s.devices {
		if device.Lease != nil && leaseExpired(device.Lease, now) {
			device.Lease = nil
			cancelAgentLocked(device)
			device.Snapshot = nil
			changed = true
		}
	}
	s.mu.Unlock()
	if changed {
		s.publishState()
	}
}

func (s *Service) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	streams := []streamController{}
	for _, device := range s.devices {
		cancelAgentLocked(device)
		if device.Stream != nil {
			streams = append(streams, device.Stream)
		}
	}
	s.mu.Unlock()
	for _, stream := range streams {
		stream.Stop()
	}
}
