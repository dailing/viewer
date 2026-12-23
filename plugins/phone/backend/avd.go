package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const legacyAVDName = "viewer-pixel7-api35"
const legacyAVDUnit = "viewer-android-emulator.service"

var avdNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

type avdRecord struct {
	Name    string `json:"name"`
	Package string `json:"package"`
	Device  string `json:"device"`
	Port    int    `json:"port"`
}

type persistedAVDs struct {
	VirtualMachines []avdRecord `json:"virtual_machines"`
}

type avdCommandRunner func(context.Context, string, string, ...string) ([]byte, error)

type AVDManager struct {
	mu        sync.Mutex
	service   *Service
	android   Android
	sdkRoot   string
	adbPath   string
	avdRoot   string
	statePath string
	runScript string
	run       avdCommandRunner
	records   map[string]avdRecord
}

func NewAVDManager(service *Service, android Android, adbPath, statePath string) (*AVDManager, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	sdkRoot := os.Getenv("ANDROID_SDK_ROOT")
	if sdkRoot == "" {
		sdkRoot = filepath.Join(home, "Android", "Sdk")
	}
	manager := &AVDManager{
		service: service, android: android, sdkRoot: sdkRoot, adbPath: adbPath,
		avdRoot: filepath.Join(home, ".android", "avd"), statePath: statePath,
		runScript: filepath.Join(home, "Android", "run-viewer-emulator"), run: runAVDCommand,
		records: map[string]avdRecord{},
	}
	if data, err := os.ReadFile(statePath); err == nil {
		var saved persistedAVDs
		if err := json.Unmarshal(data, &saved); err != nil {
			return nil, err
		}
		for _, record := range saved.VirtualMachines {
			if validAVDName(record.Name) && validEmulatorPort(record.Port) {
				manager.records[record.Name] = record
			}
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return manager, nil
}

func runAVDCommand(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, name, args...)
	command.Stdin = strings.NewReader(stdin)
	stdout := &limitedBuffer{max: 128 * 1024}
	stderr := &limitedBuffer{max: 32 * 1024}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		message := cleanText(stderr.buffer.String(), 1600)
		if message == "" {
			message = err.Error()
		}
		return stdout.buffer.Bytes(), errorf("avd_command_failed", "%s: %s", filepath.Base(name), message)
	}
	if stdout.overflow {
		return nil, errorf("avd_output_too_large", "%s output exceeded the command limit", filepath.Base(name))
	}
	return stdout.buffer.Bytes(), nil
}

func validAVDName(name string) bool { return avdNamePattern.MatchString(name) }
func validEmulatorPort(port int) bool {
	return port >= 5554 && port <= 5684 && port%2 == 0
}
func avdSerial(port int) string  { return "emulator-" + strconv.Itoa(port) }
func avdUnit(name string) string { return "viewer-phone-avd-" + name + ".service" }

func (m *AVDManager) emulatorPath() string {
	return filepath.Join(m.sdkRoot, "emulator", "emulator")
}
func (m *AVDManager) avdManagerPath() string {
	return filepath.Join(m.sdkRoot, "cmdline-tools", "latest", "bin", "avdmanager")
}
func (m *AVDManager) saveLocked() error {
	saved := persistedAVDs{}
	for _, record := range m.records {
		saved.VirtualMachines = append(saved.VirtualMachines, record)
	}
	sort.Slice(saved.VirtualMachines, func(i, j int) bool { return saved.VirtualMachines[i].Name < saved.VirtualMachines[j].Name })
	return atomicSave(m.statePath, saved)
}

func (m *AVDManager) listLocked(ctx context.Context) ([]string, error) {
	output, err := m.run(ctx, "", m.emulatorPath(), "-list-avds")
	if err != nil {
		return nil, err
	}
	names := []string{}
	for _, line := range strings.Split(string(output), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !validAVDName(name) {
			return nil, errorf("invalid_avd_name", "local AVD name %q is not supported", name)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	return names, nil
}

func (m *AVDManager) allocatedPorts(devices []ADBDevice) map[int]bool {
	used := map[int]bool{}
	for _, record := range m.records {
		used[record.Port] = true
	}
	for _, device := range devices {
		if port, err := strconv.Atoi(strings.TrimPrefix(device.Serial, "emulator-")); strings.HasPrefix(device.Serial, "emulator-") && err == nil {
			used[port] = true
		}
	}
	return used
}

func (m *AVDManager) reconcileLocked(ctx context.Context, names []string, devices []ADBDevice) error {
	changed := false
	used := m.allocatedPorts(devices)
	for _, name := range names {
		if _, ok := m.records[name]; ok {
			continue
		}
		port := 0
		if name == legacyAVDName {
			claimed := false
			for otherName, record := range m.records {
				if otherName != name && record.Port == 5554 {
					claimed = true
				}
			}
			if !claimed {
				port = 5554
			}
		}
		if port == 0 {
			for candidate := 5554; candidate <= 5684; candidate += 2 {
				if !used[candidate] {
					port = candidate
					break
				}
			}
		}
		if port == 0 {
			return errorf("avd_port_exhausted", "no fixed Android emulator console port is available")
		}
		m.records[name] = avdRecord{Name: name, Device: "pixel_7", Port: port}
		used[port] = true
		changed = true
	}
	for name := range m.records {
		found := false
		for _, candidate := range names {
			if candidate == name {
				found = true
				break
			}
		}
		if !found {
			delete(m.records, name)
			changed = true
		}
	}
	if changed {
		return m.saveLocked()
	}
	return nil
}

func (m *AVDManager) runtimeLocked(ctx context.Context, record avdRecord, devices []ADBDevice) (bool, bool, string) {
	serial := avdSerial(record.Port)
	online := false
	for _, device := range devices {
		if device.Serial == serial && device.State == "device" {
			online = true
			break
		}
	}
	output, _ := m.run(ctx, "", "systemctl", "--user", "is-active", avdUnit(record.Name))
	serviceState := strings.TrimSpace(string(output))
	active := serviceState == "active" || serviceState == "activating"
	if record.Name == legacyAVDName && !active {
		legacyOutput, _ := m.run(ctx, "", "systemctl", "--user", "is-active", legacyAVDUnit)
		legacyState := strings.TrimSpace(string(legacyOutput))
		active = legacyState == "active" || legacyState == "activating"
		if active {
			serviceState = legacyState
		}
	}
	return active, online, serviceState
}

func (m *AVDManager) systemImages() []map[string]string {
	images := []map[string]string{}
	root := filepath.Join(m.sdkRoot, "system-images")
	apis, _ := os.ReadDir(root)
	for _, api := range apis {
		if !api.IsDir() {
			continue
		}
		vendors, _ := os.ReadDir(filepath.Join(root, api.Name()))
		for _, vendor := range vendors {
			if !vendor.IsDir() {
				continue
			}
			abis, _ := os.ReadDir(filepath.Join(root, api.Name(), vendor.Name()))
			for _, abi := range abis {
				if !abi.IsDir() {
					continue
				}
				directory := filepath.Join(root, api.Name(), vendor.Name(), abi.Name())
				if _, err := os.Stat(filepath.Join(directory, "system.img")); err != nil {
					continue
				}
				pkg := "system-images;" + api.Name() + ";" + vendor.Name() + ";" + abi.Name()
				images = append(images, map[string]string{"package": pkg, "label": api.Name() + " · " + vendor.Name() + " · " + abi.Name()})
			}
		}
	}
	sort.Slice(images, func(i, j int) bool { return images[i]["package"] < images[j]["package"] })
	return images
}

func (m *AVDManager) resourcesLocked(ctx context.Context) (map[string]any, error) {
	names, err := m.listLocked(ctx)
	if err != nil {
		return nil, err
	}
	devices, err := m.android.Devices(ctx)
	if err != nil {
		return nil, err
	}
	if err := m.reconcileLocked(ctx, names, devices); err != nil {
		return nil, err
	}
	validSerials := map[string]bool{}
	for _, name := range names {
		validSerials[avdSerial(m.records[name].Port)] = true
	}
	m.service.PruneUnmanagedEmulators(validSerials)
	managed := map[string]bool{}
	for _, item := range m.service.State()["devices"].([]map[string]any) {
		managed[item["serial"].(string)] = item["managed"].(bool)
	}
	machines := []map[string]any{}
	for _, name := range names {
		record := m.records[name]
		active, online, serviceState := m.runtimeLocked(ctx, record, devices)
		status := "stopped"
		if online {
			status = "running"
		} else if active {
			status = "starting"
		} else if serviceState == "failed" {
			status = "failed"
		}
		machines = append(machines, map[string]any{
			"name": name, "package": record.Package, "device": record.Device, "port": record.Port,
			"serial": avdSerial(record.Port), "device_id": deviceID(avdSerial(record.Port)),
			"status": status, "running": online, "service_active": active, "managed": managed[avdSerial(record.Port)],
		})
	}
	return map[string]any{"virtual_machines": machines, "system_images": m.systemImages(), "devices": m.service.State()["devices"]}, nil
}

func (m *AVDManager) Resources(ctx context.Context) (map[string]any, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resourcesLocked(ctx)
}

func (m *AVDManager) recordLocked(ctx context.Context, name string) (avdRecord, error) {
	if !validAVDName(name) {
		return avdRecord{}, errorf("invalid_avd_name", "AVD name must match %s", avdNamePattern.String())
	}
	names, err := m.listLocked(ctx)
	if err != nil {
		return avdRecord{}, err
	}
	devices, err := m.android.Devices(ctx)
	if err != nil {
		return avdRecord{}, err
	}
	if err := m.reconcileLocked(ctx, names, devices); err != nil {
		return avdRecord{}, err
	}
	record, ok := m.records[name]
	if !ok {
		return avdRecord{}, errorf("avd_not_found", "unknown Android virtual machine %q", name)
	}
	return record, nil
}

func (m *AVDManager) Create(ctx context.Context, name, packageName, device string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !validAVDName(name) {
		return errorf("invalid_avd_name", "use 1–64 letters, digits, underscores or hyphens; start with a letter or digit")
	}
	if device == "" {
		device = "pixel_7"
	}
	if !validAVDName(device) {
		return errorf("invalid_device_profile", "invalid Android device profile")
	}
	packageOK := false
	for _, image := range m.systemImages() {
		if image["package"] == packageName {
			packageOK = true
			break
		}
	}
	if !packageOK {
		return errorf("system_image_not_found", "select an installed Android system image")
	}
	names, err := m.listLocked(ctx)
	if err != nil {
		return err
	}
	for _, existing := range names {
		if existing == name {
			return errorf("avd_exists", "an Android virtual machine with this name already exists")
		}
	}
	_, err = m.run(ctx, "no\n", m.avdManagerPath(), "create", "avd", "--name", name, "--package", packageName, "--device", device)
	if err != nil {
		return err
	}
	if err := m.configure(name); err != nil {
		return err
	}
	devices, err := m.android.Devices(ctx)
	if err != nil {
		return err
	}
	used := m.allocatedPorts(devices)
	port := 0
	for candidate := 5554; candidate <= 5684; candidate += 2 {
		if !used[candidate] {
			port = candidate
			break
		}
	}
	if port == 0 {
		return errorf("avd_port_exhausted", "AVD was created but no fixed emulator port is available")
	}
	m.records[name] = avdRecord{Name: name, Package: packageName, Device: device, Port: port}
	return m.saveLocked()
}

func (m *AVDManager) configure(name string) error {
	path := filepath.Join(m.avdRoot, name+".avd", "config.ini")
	data, err := os.ReadFile(path)
	if err != nil {
		return errorf("avd_config_missing", "AVD was created but its config.ini is unavailable: %v", err)
	}
	values := map[string]string{"hw.ramSize": "4096", "hw.cpu.ncore": "4", "disk.dataPartition.size": "10G", "hw.keyboard": "yes"}
	seen := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for index, line := range lines {
		key, _, ok := strings.Cut(line, "=")
		if value, wanted := values[key]; ok && wanted {
			lines[index] = key + "=" + value
			seen[key] = true
		}
	}
	for key, value := range values {
		if !seen[key] {
			lines = append(lines, key+"="+value)
		}
	}
	return os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o600)
}

func (m *AVDManager) disableLegacy(name string) {
	if name == legacyAVDName {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = m.run(ctx, "", "systemctl", "--user", "disable", legacyAVDUnit)
	}
}

func (m *AVDManager) Start(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.recordLocked(ctx, name)
	if err != nil {
		return err
	}
	devices, err := m.android.Devices(ctx)
	if err != nil {
		return err
	}
	active, online, _ := m.runtimeLocked(ctx, record, devices)
	if !active && !online {
		args := []string{"--user", "--quiet", "--collect", "--unit", avdUnit(name),
			"--property=Restart=on-failure", "--property=RestartSec=10s",
			"--setenv=ANDROID_SDK_ROOT=" + m.sdkRoot, "--setenv=ANDROID_HOME=" + m.sdkRoot,
			"--setenv=VIEWER_AVD_NAME=" + name, "--setenv=VIEWER_AVD_PORT=" + strconv.Itoa(record.Port), m.runScript}
		if _, err := m.run(ctx, "", "systemd-run", args...); err != nil {
			return err
		}
	}
	m.disableLegacy(name)
	return m.service.ManageSerial(avdSerial(record.Port), name, true)
}

func (m *AVDManager) Stop(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.recordLocked(ctx, name)
	if err != nil {
		return err
	}
	_, _ = m.run(ctx, "", "systemctl", "--user", "stop", avdUnit(name))
	if name == legacyAVDName {
		_, _ = m.run(ctx, "", "systemctl", "--user", "stop", legacyAVDUnit)
	}
	_, _ = m.run(ctx, "", m.adbPath, "-s", avdSerial(record.Port), "emu", "kill")
	_, _ = m.run(ctx, "", "systemctl", "--user", "reset-failed", avdUnit(name))
	deadline := time.Now().Add(8 * time.Second)
	for {
		devices, devicesErr := m.android.Devices(ctx)
		if devicesErr == nil {
			active, online, _ := m.runtimeLocked(ctx, record, devices)
			if !active && !online {
				return m.service.ManageSerial(avdSerial(record.Port), "", false)
			}
		}
		if time.Now().After(deadline) {
			return errorf("avd_stop_failed", "Android virtual machine %q is still running", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func (m *AVDManager) Delete(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	record, err := m.recordLocked(ctx, name)
	if err != nil {
		return err
	}
	devices, err := m.android.Devices(ctx)
	if err != nil {
		return err
	}
	active, online, _ := m.runtimeLocked(ctx, record, devices)
	if active || online {
		return errorf("avd_running", "stop the Android virtual machine before deleting it")
	}
	if _, err := m.run(ctx, "", m.avdManagerPath(), "delete", "avd", "--name", name); err != nil {
		return err
	}
	delete(m.records, name)
	if err := m.saveLocked(); err != nil {
		return err
	}
	return m.service.ManageSerial(avdSerial(record.Port), "", false)
}
