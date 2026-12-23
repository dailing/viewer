package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type fakeAVDCommands struct {
	android  *fakeAndroid
	avdRoot  string
	avds     []string
	active   map[string]string
	commands []string
}

func (f *fakeAVDCommands) run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	f.commands = append(f.commands, filepath.Base(name)+" "+strings.Join(args, " "))
	switch filepath.Base(name) {
	case "emulator":
		return []byte(strings.Join(f.avds, "\n") + "\n"), nil
	case "systemctl":
		if len(args) >= 3 && args[1] == "is-active" {
			unit := args[2]
			state := f.active[unit]
			if state == "" {
				state = "inactive"
			}
			return []byte(state + "\n"), nil
		}
		if len(args) >= 3 && args[1] == "stop" {
			f.active[args[2]] = "inactive"
		}
		return nil, nil
	case "systemd-run":
		for index, arg := range args {
			if arg == "--unit" && index+1 < len(args) {
				f.active[args[index+1]] = "active"
			}
		}
		return nil, nil
	case "adb":
		if len(args) >= 4 && args[2] == "emu" && args[3] == "kill" {
			kept := f.android.devices[:0]
			for _, device := range f.android.devices {
				if device.Serial != args[1] {
					kept = append(kept, device)
				}
			}
			f.android.devices = kept
		}
		return nil, nil
	case "avdmanager":
		if len(args) < 2 {
			return nil, nil
		}
		var avdName string
		for index, arg := range args {
			if arg == "--name" && index+1 < len(args) {
				avdName = args[index+1]
			}
		}
		switch args[0] + " " + args[1] {
		case "create avd":
			f.avds = append(f.avds, avdName)
			directory := filepath.Join(f.avdRoot, avdName+".avd")
			if err := os.MkdirAll(directory, 0o700); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(directory, "config.ini"), []byte("hw.ramSize=2048\nhw.cpu.ncore=2\n"), 0o600); err != nil {
				return nil, err
			}
		case "delete avd":
			kept := f.avds[:0]
			for _, existing := range f.avds {
				if existing != avdName {
					kept = append(kept, existing)
				}
			}
			f.avds = kept
			if err := os.RemoveAll(filepath.Join(f.avdRoot, avdName+".avd")); err != nil {
				return nil, err
			}
		}
	}
	return nil, nil
}

func newAVDTest(t *testing.T) (*AVDManager, *fakeAVDCommands, *Service) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("HOME", root)
	sdk := filepath.Join(root, "Android", "Sdk")
	t.Setenv("ANDROID_SDK_ROOT", sdk)
	image := filepath.Join(sdk, "system-images", "android-35", "google_apis", "x86_64")
	if err := os.MkdirAll(image, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "system.img"), []byte("image"), 0o600); err != nil {
		t.Fatal(err)
	}
	android := &fakeAndroid{}
	service, err := NewService(nil, filepath.Join(root, "devices.json"), android, func(string, string) streamController { return &fakeStream{} })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Close)
	manager, err := NewAVDManager(service, android, "adb", filepath.Join(root, "avds.json"))
	if err != nil {
		t.Fatal(err)
	}
	commands := &fakeAVDCommands{android: android, avdRoot: filepath.Join(root, ".android", "avd"), active: map[string]string{}}
	manager.run = commands.run
	return manager, commands, service
}

func TestAVDCreateStartStopDeleteLifecycle(t *testing.T) {
	manager, commands, _ := newAVDTest(t)
	const name = "viewer-test-avd"
	const packageName = "system-images;android-35;google_apis;x86_64"
	if err := manager.Create(context.Background(), name, packageName, "pixel_7"); err != nil {
		t.Fatal(err)
	}
	record := manager.records[name]
	if record.Port != 5554 || record.Package != packageName {
		t.Fatalf("created AVD record = %+v", record)
	}
	config, err := os.ReadFile(filepath.Join(manager.avdRoot, name+".avd", "config.ini"))
	if err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"hw.ramSize=4096", "hw.cpu.ncore=4", "disk.dataPartition.size=10G", "hw.keyboard=yes"} {
		if !strings.Contains(string(config), wanted) {
			t.Fatalf("AVD config missing %q:\n%s", wanted, config)
		}
	}
	if err := manager.Start(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	status, err := serviceStatus(manager.service, deviceID("emulator-5554"))
	if err != nil || status["managed"] != true {
		t.Fatalf("starting AVD was not managed: %+v, %v", status, err)
	}
	resources, err := manager.Resources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	machines := resources["virtual_machines"].([]map[string]any)
	if len(machines) != 1 || machines[0]["status"] != "starting" {
		t.Fatalf("AVD starting resources = %+v", machines)
	}
	if err := manager.Delete(context.Background(), name); err == nil || !strings.Contains(err.Error(), "before deleting") {
		t.Fatalf("running AVD delete error = %v", err)
	}
	if err := manager.Stop(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	status, err = serviceStatus(manager.service, deviceID("emulator-5554"))
	if err != nil || status["managed"] != false {
		t.Fatalf("stopped AVD remained managed: %+v, %v", status, err)
	}
	if err := manager.Delete(context.Background(), name); err != nil {
		t.Fatal(err)
	}
	if _, exists := manager.records[name]; exists {
		t.Fatal("deleted AVD retained its fixed-port record")
	}
	resources, err = manager.Resources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if devices := resources["devices"].([]map[string]any); len(devices) != 0 {
		t.Fatalf("deleted AVD retained an unmanaged device record: %+v", devices)
	}
	joined := strings.Join(commands.commands, "\n")
	for _, wanted := range []string{"avdmanager create avd", "systemd-run --user", "VIEWER_AVD_NAME=" + name, "VIEWER_AVD_PORT=5554", "systemctl --user stop", "adb -s emulator-5554 emu kill", "avdmanager delete avd"} {
		if !strings.Contains(joined, wanted) {
			t.Fatalf("AVD commands missing %q:\n%s", wanted, joined)
		}
	}
}

func TestExistingAVDKeepsActiveADBPort(t *testing.T) {
	manager, _, _ := newAVDTest(t)
	manager.android.(*fakeAndroid).devices = []ADBDevice{{Serial: "emulator-5554", State: "device", Model: "sdk_gphone64_x86_64"}}
	manager.run = func(ctx context.Context, stdin string, name string, args ...string) ([]byte, error) {
		if filepath.Base(name) == "emulator" {
			return []byte(legacyAVDName + "\n"), nil
		}
		if filepath.Base(name) == "systemctl" && len(args) >= 3 && args[1] == "is-active" {
			return []byte("inactive\n"), nil
		}
		return nil, nil
	}
	resources, err := manager.Resources(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	machine := resources["virtual_machines"].([]map[string]any)[0]
	if machine["port"] != 5554 || machine["status"] != "running" {
		t.Fatalf("existing AVD runtime = %+v", machine)
	}
	if err := manager.Start(context.Background(), legacyAVDName); err != nil {
		t.Fatal(err)
	}
	status, err := serviceStatus(manager.service, deviceID("emulator-5554"))
	if err != nil || status["managed"] != true {
		t.Fatalf("running existing AVD was not managed: %+v, %v", status, err)
	}
}

func serviceStatus(service *Service, id string) (map[string]any, error) {
	return service.DeviceStatus(id)
}

func TestEmulatorPortValidation(t *testing.T) {
	for port := 5554; port <= 5684; port += 2 {
		if !validEmulatorPort(port) || avdSerial(port) != "emulator-"+strconv.Itoa(port) {
			t.Fatalf("valid emulator port rejected: %d", port)
		}
	}
	for _, port := range []int{5553, 5555, 5686} {
		if validEmulatorPort(port) {
			t.Fatalf("invalid emulator port accepted: %d", port)
		}
	}
}
