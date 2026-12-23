package main

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ADBDevice struct {
	Serial string
	State  string
	Model  string
}

type ADB struct {
	Path string
}

type limitedBuffer struct {
	buffer   bytes.Buffer
	max      int
	overflow bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	remaining := b.max - b.buffer.Len()
	if remaining > 0 {
		if len(data) > remaining {
			b.buffer.Write(data[:remaining])
			b.overflow = true
		} else {
			b.buffer.Write(data)
		}
	} else if len(data) > 0 {
		b.overflow = true
	}
	return len(data), nil
}

func (a *ADB) output(ctx context.Context, serial string, limit int, args ...string) ([]byte, error) {
	if a.Path == "" {
		a.Path = "adb"
	}
	commandArgs := make([]string, 0, len(args)+2)
	if serial != "" {
		commandArgs = append(commandArgs, "-s", serial)
	}
	commandArgs = append(commandArgs, args...)
	command := exec.CommandContext(ctx, a.Path, commandArgs...)
	stdout := &limitedBuffer{max: limit}
	stderr := &limitedBuffer{max: 32 * 1024}
	command.Stdout = stdout
	command.Stderr = stderr
	if err := command.Run(); err != nil {
		message := cleanText(stderr.buffer.String(), 1200)
		if message == "" {
			message = err.Error()
		}
		return nil, errorf("adb_error", "adb %s: %s", strings.Join(args, " "), message)
	}
	if stdout.overflow {
		return nil, errorf("adb_output_too_large", "adb %s exceeded %d bytes", strings.Join(args, " "), limit)
	}
	return stdout.buffer.Bytes(), nil
}

func (a *ADB) Devices(ctx context.Context) ([]ADBDevice, error) {
	output, err := a.output(ctx, "", 1024*1024, "devices", "-l")
	if err != nil {
		return nil, err
	}
	var devices []ADBDevice
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] == "List" || strings.HasPrefix(fields[0], "*") {
			continue
		}
		device := ADBDevice{Serial: fields[0], State: fields[1]}
		for _, field := range fields[2:] {
			if strings.HasPrefix(field, "model:") {
				device.Model = strings.TrimPrefix(field, "model:")
			}
		}
		devices = append(devices, device)
	}
	return devices, nil
}

var sizePattern = regexp.MustCompile(`(?m)(Physical|Override) size:\s*(\d+)x(\d+)`)
var orientationPattern = regexp.MustCompile(`SurfaceOrientation:\s*(\d)`)

func (a *ADB) DisplaySize(ctx context.Context, serial string) (Viewport, error) {
	output, err := a.output(ctx, serial, 64*1024, "shell", "wm", "size")
	if err != nil {
		return Viewport{}, err
	}
	matches := sizePattern.FindAllStringSubmatch(string(output), -1)
	if len(matches) == 0 {
		return Viewport{}, errorf("display_unavailable", "could not parse Android display size")
	}
	match := matches[len(matches)-1]
	width, _ := strconv.Atoi(match[2])
	height, _ := strconv.Atoi(match[3])
	orientationCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if dump, dumpErr := a.output(orientationCtx, serial, 1024*1024, "shell", "dumpsys", "input"); dumpErr == nil {
		if orientation := orientationPattern.FindStringSubmatch(string(dump)); len(orientation) == 2 {
			if orientation[1] == "1" || orientation[1] == "3" {
				width, height = height, width
			}
		}
	}
	if width <= 0 || height <= 0 {
		return Viewport{}, errorf("display_unavailable", "Android returned an invalid display size")
	}
	return Viewport{Width: width, Height: height}, nil
}

func (a *ADB) Tap(ctx context.Context, serial string, x, y int) error {
	_, err := a.output(ctx, serial, 64*1024, "shell", "input", "tap", strconv.Itoa(x), strconv.Itoa(y))
	return err
}

func (a *ADB) Swipe(ctx context.Context, serial string, x, y, endX, endY, durationMS int) error {
	_, err := a.output(ctx, serial, 64*1024, "shell", "input", "swipe", strconv.Itoa(x), strconv.Itoa(y), strconv.Itoa(endX), strconv.Itoa(endY), strconv.Itoa(durationMS))
	return err
}

var keyCodes = map[string]string{
	"back": "KEYCODE_BACK", "home": "KEYCODE_HOME", "recents": "KEYCODE_APP_SWITCH",
	"enter": "KEYCODE_ENTER", "delete": "KEYCODE_DEL", "forward_delete": "KEYCODE_FORWARD_DEL",
	"tab": "KEYCODE_TAB", "space": "KEYCODE_SPACE", "up": "KEYCODE_DPAD_UP",
	"down": "KEYCODE_DPAD_DOWN", "left": "KEYCODE_DPAD_LEFT", "right": "KEYCODE_DPAD_RIGHT",
	"power": "KEYCODE_POWER", "volume_up": "KEYCODE_VOLUME_UP", "volume_down": "KEYCODE_VOLUME_DOWN",
	"mute": "KEYCODE_MUTE", "menu": "KEYCODE_MENU", "search": "KEYCODE_SEARCH",
}

func validKey(key string) bool {
	_, ok := keyCodes[strings.ToLower(key)]
	return ok
}

func (a *ADB) Key(ctx context.Context, serial, key string) error {
	code, ok := keyCodes[strings.ToLower(key)]
	if !ok {
		return errorf("invalid_key", "unsupported Android key %q", key)
	}
	_, err := a.output(ctx, serial, 64*1024, "shell", "input", "keyevent", code)
	return err
}

func (a *ADB) Text(ctx context.Context, serial, text string) error {
	if text == "" || len(text) > 4096 || strings.ContainsAny(text, "\r\n") {
		return errorf("invalid_text", "text must contain 1–4096 single-line bytes")
	}
	text = strings.ReplaceAll(text, " ", "%s")
	_, err := a.output(ctx, serial, 64*1024, "shell", "input", "text", deviceShellQuote(text))
	return err
}

func validPackage(name string) bool {
	if name == "" || len(name) > 255 || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			return false
		}
		for index, char := range part {
			if !(char == '_' || char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || index > 0 && char >= '0' && char <= '9') {
				return false
			}
		}
	}
	return true
}

func (a *ADB) Launch(ctx context.Context, serial, packageName string) error {
	if !validPackage(packageName) {
		return errorf("invalid_package", "invalid Android package name")
	}
	_, err := a.output(ctx, serial, 256*1024, "shell", "monkey", "-p", packageName, "-c", "android.intent.category.LAUNCHER", "1")
	return err
}

func (a *ADB) OpenLink(ctx context.Context, serial, rawURL string) error {
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errorf("invalid_url", "only absolute HTTP(S) links are supported")
	}
	_, err = a.output(ctx, serial, 64*1024, "shell", "am", "start", "-a", "android.intent.action.VIEW", "-d", deviceShellQuote(rawURL))
	return err
}

func deviceShellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

func (a *ADB) Apps(ctx context.Context, serial string) ([]string, error) {
	output, err := a.output(ctx, serial, 2*1024*1024, "shell", "cmd", "package", "list", "packages")
	if err != nil {
		return nil, err
	}
	var apps []string
	for _, line := range strings.Split(string(output), "\n") {
		if name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "package:")); validPackage(name) {
			apps = append(apps, name)
		}
	}
	sort.Strings(apps)
	return apps, nil
}

func (a *ADB) SnapshotXML(ctx context.Context, serial string) ([]byte, error) {
	const path = "/data/local/tmp/viewer-phone-ui.xml"
	if _, err := a.output(ctx, serial, 256*1024, "shell", "uiautomator", "dump", path); err != nil {
		return nil, errorf("snapshot_failed", "uiautomator dump failed: %v", err)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = a.output(cleanupCtx, serial, 64*1024, "shell", "rm", "-f", path)
	}()
	output, err := a.output(ctx, serial, 8*1024*1024, "exec-out", "cat", path)
	if err != nil {
		return nil, err
	}
	if !bytes.Contains(output, []byte("<hierarchy")) {
		return nil, errorf("snapshot_failed", "Android returned no UI hierarchy")
	}
	return output, nil
}

func (a *ADB) Screenshot(ctx context.Context, serial string) ([]byte, error) {
	output, err := a.output(ctx, serial, 24*1024*1024, "exec-out", "screencap", "-p")
	if err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(output, []byte("\x89PNG\r\n\x1a\n")) {
		return nil, errorf("screenshot_failed", "Android returned an invalid PNG screenshot")
	}
	return output, nil
}

func (a *ADB) Notifications(ctx context.Context, serial string) error {
	_, err := a.output(ctx, serial, 64*1024, "shell", "cmd", "statusbar", "expand-notifications")
	return err
}

func adbCommandError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprint(err)
}
