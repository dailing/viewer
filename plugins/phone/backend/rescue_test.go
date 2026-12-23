package main

import (
	"context"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

type fakeRescueCommands struct {
	units    map[string]string // unit -> systemctl active state
	serials  []string          // adb-online emulator serials
	calls    []string
	stopFlip bool // whether systemctl stop actually flips the unit inactive
}

func (f *fakeRescueCommands) run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, filepath.Base(name)+" "+strings.Join(args, " "))
	switch filepath.Base(name) {
	case "systemctl":
		if len(args) >= 2 && args[1] == "list-units" {
			lines := []string{}
			for unit, state := range f.units {
				if strings.HasPrefix(unit, "viewer-phone-avd-") {
					lines = append(lines, unit+" loaded "+state+" running Viewer AVD")
				}
			}
			sort.Strings(lines)
			return []byte(strings.Join(lines, "\n") + "\n"), nil
		}
		if len(args) >= 3 && args[1] == "stop" {
			if f.stopFlip {
				f.units[args[2]] = "inactive"
			}
			return nil, nil
		}
		if len(args) >= 3 && args[1] == "is-active" {
			state := f.units[args[2]]
			if state == "" {
				state = "inactive"
			}
			return []byte(state + "\n"), nil
		}
	case "adb":
		if len(args) >= 1 && args[0] == "devices" {
			lines := []string{"List of devices attached"}
			for _, serial := range f.serials {
				lines = append(lines, serial+"\tdevice")
			}
			return []byte(strings.Join(lines, "\n") + "\n"), nil
		}
		if len(args) >= 4 && args[2] == "emu" && args[3] == "kill" {
			kept := f.serials[:0]
			for _, serial := range f.serials {
				if serial != args[1] {
					kept = append(kept, serial)
				}
			}
			f.serials = kept
			return nil, nil
		}
	}
	return nil, nil
}

func TestRescueStopAVDsStopsUnitsAndEmulators(t *testing.T) {
	fake := &fakeRescueCommands{
		units: map[string]string{
			"viewer-phone-avd-alpha.service": "active",
			"viewer-phone-avd-beta.service":  "active",
		},
		serials:  []string{"emulator-5554"},
		stopFlip: true,
	}
	out := &strings.Builder{}
	if err := rescueStopAVDs(context.Background(), fake.run, "adb", out); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{
		"stopped systemd unit viewer-phone-avd-alpha.service",
		"stopped systemd unit viewer-phone-avd-beta.service",
		"killed emulator-5554",
		"all Android virtual machines are stopped",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("rescue output missing %q:\n%s", want, text)
		}
	}
	if len(fake.serials) != 0 {
		t.Fatalf("emulator survived emu kill: %v", fake.serials)
	}
	for unit, state := range fake.units {
		if state != "inactive" {
			t.Fatalf("unit %s still %s", unit, state)
		}
	}
}

func TestRescueStopAVDsReportsSurvivors(t *testing.T) {
	fake := &fakeRescueCommands{
		units: map[string]string{"viewer-phone-avd-stuck.service": "active"},
		// stopFlip stays false: systemctl stop never takes effect.
	}
	savedTimeout, savedInterval := rescueVerifyTimeout, rescuePollInterval
	rescueVerifyTimeout, rescuePollInterval = 300*time.Millisecond, 20*time.Millisecond
	defer func() { rescueVerifyTimeout, rescuePollInterval = savedTimeout, savedInterval }()

	out := &strings.Builder{}
	err := rescueStopAVDs(context.Background(), fake.run, "adb", out)
	if err == nil || !strings.Contains(err.Error(), "viewer-phone-avd-stuck.service") {
		t.Fatalf("expected rescue_incomplete naming the survivor, got %v", err)
	}
}

func TestRescueStopAVDsNoopWhenNothingRuns(t *testing.T) {
	fake := &fakeRescueCommands{units: map[string]string{}, stopFlip: true}
	out := &strings.Builder{}
	if err := rescueStopAVDs(context.Background(), fake.run, "adb", out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "all Android virtual machines are stopped") {
		t.Fatalf("unexpected output: %s", out.String())
	}
	// The legacy unit is always probed so pre-rename deployments stay covered.
	joined := strings.Join(fake.calls, "\n")
	if !strings.Contains(joined, "systemctl --user stop "+legacyAVDUnit) {
		t.Fatalf("legacy unit was not stopped:\n%s", joined)
	}
}
