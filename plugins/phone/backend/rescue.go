package main

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"
)

// Rescue for the plugin manager (framework v1.50): `backend/run
// --rescue-stop-avds` is a one-shot, bus-free cleanup declared in
// plugin.json so the manager pane can stop every viewer.phone Android
// virtual machine while the backend itself is offline — the normal
// avd_stop RPC needs a running backend. It stops every viewer-phone-avd-*
// user unit plus the legacy unit, emu-kills any emulator still registered
// with adb, then verifies nothing is left.

var (
	rescueVerifyTimeout = 30 * time.Second
	rescuePollInterval  = 300 * time.Millisecond
)

func rescueUnits(ctx context.Context, run avdCommandRunner) []string {
	units := []string{legacyAVDUnit}
	output, err := run(ctx, "", "systemctl", "--user", "list-units", "--all", "--no-legend", "--plain", "viewer-phone-avd-*")
	if err != nil {
		return units
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.HasPrefix(fields[0], "viewer-phone-avd-") && fields[0] != legacyAVDUnit {
			units = append(units, fields[0])
		}
	}
	sort.Strings(units)
	return units
}

// rescueEmulatorSerials lists emulator serials currently online in adb;
// an unreachable adb simply yields none (unit state remains authoritative).
func rescueEmulatorSerials(ctx context.Context, run avdCommandRunner, adbPath string) []string {
	output, err := run(ctx, "", adbPath, "devices")
	if err != nil {
		return nil
	}
	serials := []string{}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == "device" && strings.HasPrefix(fields[0], "emulator-") {
			serials = append(serials, fields[0])
		}
	}
	sort.Strings(serials)
	return serials
}

func rescueStopAVDs(ctx context.Context, run avdCommandRunner, adbPath string, out io.Writer) error {
	units := rescueUnits(ctx, run)
	for _, unit := range units {
		if _, err := run(ctx, "", "systemctl", "--user", "stop", unit); err == nil {
			fmt.Fprintf(out, "stopped systemd unit %s\n", unit)
		}
	}
	for _, serial := range rescueEmulatorSerials(ctx, run, adbPath) {
		if _, err := run(ctx, "", adbPath, "-s", serial, "emu", "kill"); err == nil {
			fmt.Fprintf(out, "killed %s\n", serial)
		}
	}
	deadline := time.Now().Add(rescueVerifyTimeout)
	for {
		left := []string{}
		for _, unit := range units {
			output, _ := run(ctx, "", "systemctl", "--user", "is-active", unit)
			if state := strings.TrimSpace(string(output)); state == "active" || state == "activating" {
				left = append(left, unit)
			}
		}
		left = append(left, rescueEmulatorSerials(ctx, run, adbPath)...)
		if len(left) == 0 {
			fmt.Fprintln(out, "all Android virtual machines are stopped")
			return nil
		}
		if time.Now().After(deadline) {
			return errorf("rescue_incomplete", "still running: %s", strings.Join(left, ", "))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(rescuePollInterval):
		}
	}
}
