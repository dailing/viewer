// Plugin-declared rescue commands (framework v1.50): a plugin package may
// carry an optional "rescue" block in its plugin.json describing a one-shot
// cleanup command for resources that outlive the backend process (virtual
// machines, daemons, mounts). The supervisor only executes the declared
// argv; all resource semantics stay plugin-owned, keeping the core
// plugin-agnostic. The manager pane surfaces the hint plus a one-click
// button whenever the plugin is not running.
package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"viewer/sdk/go/busclient"
)

const (
	rescueTimeout     = 90 * time.Second
	rescueOutputLimit = 32 * 1024
	rescueLabelLimit  = 80
	rescueHintLimit   = 300
	rescueErrorTail   = 800
)

// rescueSpec is the optional "rescue" block of a plugin's plugin.json.
type rescueSpec struct {
	Label   string   `json:"label,omitempty"`
	Hint    string   `json:"hint,omitempty"`
	Command []string `json:"command,omitempty"`
}

// readRescueSpec loads and validates the rescue block from
// <pluginPath>/plugin.json. Any read/parse/validation problem yields nil:
// rescue metadata is optional and must never break the manager list.
func readRescueSpec(pluginPath string) *rescueSpec {
	data, err := os.ReadFile(filepath.Join(pluginPath, "plugin.json"))
	if err != nil {
		return nil
	}
	var decoded struct {
		Rescue *rescueSpec `json:"rescue"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil || decoded.Rescue == nil {
		return nil
	}
	spec := decoded.Rescue
	if len(spec.Command) == 0 || len(spec.Command) > 16 {
		return nil
	}
	for _, part := range spec.Command {
		if strings.TrimSpace(part) == "" {
			return nil
		}
	}
	if len(spec.Label) > rescueLabelLimit || len(spec.Hint) > rescueHintLimit {
		return nil
	}
	return spec
}

func (s *rescueSpec) payload() map[string]any {
	return map[string]any{"label": s.Label, "hint": s.Hint, "command": s.Command}
}

// cappedBuffer bounds captured rescue output; excess bytes are dropped.
type cappedBuffer struct {
	buffer bytes.Buffer
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if remaining := rescueOutputLimit - b.buffer.Len(); remaining > 0 {
		if len(p) > remaining {
			b.buffer.Write(p[:remaining])
		} else {
			b.buffer.Write(p)
		}
	}
	return len(p), nil
}

func rescueTail(output string) string {
	trimmed := strings.TrimSpace(output)
	if len(trimmed) > rescueErrorTail {
		trimmed = trimmed[len(trimmed)-rescueErrorTail:]
	}
	return trimmed
}

// runRescueCommand executes the declared argv once with the plugin directory
// as cwd. Unlike spawn, no --kernel-ws is appended: a rescue command must be
// self-contained because it typically runs while the plugin is offline.
func runRescueCommand(dir string, argv []string) (int, string, error) {
	executable := argv[0]
	if !filepath.IsAbs(executable) {
		executable = filepath.Join(dir, executable)
	}
	ctx, cancel := context.WithTimeout(context.Background(), rescueTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, argv[1:]...)
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	output := &cappedBuffer{}
	cmd.Stdout, cmd.Stderr = output, output
	if err := cmd.Start(); err != nil {
		return -1, "", fmt.Errorf("start %s: %w", argv[0], err)
	}
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait() }()
	select {
	case err := <-waitErr:
		if err == nil {
			return 0, output.buffer.String(), nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), output.buffer.String(), nil
		}
		return -1, output.buffer.String(), err
	case <-ctx.Done():
		_ = signalProcessGroup(cmd.Process.Pid, syscall.SIGKILL)
		<-waitErr
		return -1, output.buffer.String(), errors.New("rescue command timed out")
	}
}

// rescueRPC runs the plugin-declared rescue command while the plugin process
// itself is down, so leftover plugin-owned resources stay reachable from the
// manager pane. Per-plugin opMu serialization keeps it ordered against
// start/stop/delete of the same entry.
func (p *Plugin) rescueRPC(frame busclient.Frame) {
	value, ok := managerObject(frame)
	if !ok {
		return
	}
	id, _ := value["id"].(string)
	p.mu.Lock()
	item := p.managed[id]
	p.mu.Unlock()
	if item == nil {
		p.respondError(frame, "not_found", "no such managed plugin: "+id)
		return
	}
	go func() {
		item.opMu.Lock()
		defer item.opMu.Unlock()
		p.mu.Lock()
		state, path := item.state, item.path
		p.mu.Unlock()
		if state == StateRunning || state == StateStarting {
			p.respondError(frame, "plugin_running", "plugin "+id+" is running; a running plugin manages its own resources")
			return
		}
		spec := readRescueSpec(path)
		if spec == nil {
			p.respondError(frame, "no_rescue", "plugin "+id+" declares no rescue command in plugin.json")
			return
		}
		slog.Info("running plugin rescue command", "plugin", id, "command", spec.Command)
		exitCode, output, err := runRescueCommand(path, spec.Command)
		if err != nil {
			slog.Warn("plugin rescue command failed", "plugin", id, "error", err)
			message := err.Error()
			if tail := rescueTail(output); tail != "" {
				message += ": " + tail
			}
			p.respondError(frame, "rescue_failed", message)
			return
		}
		slog.Info("plugin rescue command finished", "plugin", id, "exit_code", exitCode)
		p.respond(frame, map[string]any{"id": id, "exit_code": exitCode, "output": output})
	}()
}
