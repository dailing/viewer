package main

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"viewer/sdk/go/busclient"
)

var manifest = busclient.Manifest{
	ID: "viewer.phone", Version: "0.2.0", Name: "Phone", Icon: "bi-phone",
	Description: "Managed Android devices and local virtual machines with live WebRTC video, remote human control and leased Agent automation.",
	Slots: map[string]any{
		"state": map[string]any{}, "watch": map[string]any{}, "unwatch": map[string]any{},
		"control": map[string]any{}, "input": map[string]any{}, "action": map[string]any{},
		"release": map[string]any{}, "apps": map[string]any{}, "screenshot": map[string]any{},
		"mcp_status": map[string]any{}, "mcp_configure": map[string]any{},
		"resources": map[string]any{}, "device_manage": map[string]any{},
		"avd_create": map[string]any{}, "avd_start": map[string]any{}, "avd_stop": map[string]any{}, "avd_delete": map[string]any{},
	},
	Emits: map[string]any{"state": map[string]any{}},
}

func main() {
	kernelWS := flag.String("kernel-ws", "ws://127.0.0.1:8765/ws", "Viewer kernel WebSocket")
	stateFile := flag.String("state-file", defaultDataPath("phone-devices.json"), "managed-device state file")
	avdStateFile := flag.String("avd-state-file", defaultDataPath("phone-avds.json"), "local Android virtual-machine state file")
	gatewayURL := flag.String("gateway-url", "http://127.0.0.1:18100", "Viewer gateway base URL for the generic media plane")
	adbPath := flag.String("adb-path", "adb", "Android Debug Bridge executable")
	frontendDir := flag.String("frontend-dir", "frontend/dist", "built frontend asset directory")
	rescueAVDs := flag.Bool("rescue-stop-avds", false, "one-shot cleanup: stop every viewer.phone Android virtual machine and exit (plugin-manager rescue command; no bus connection)")
	flag.Parse()

	if *rescueAVDs {
		rescueCtx, rescueCancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer rescueCancel()
		if err := rescueStopAVDs(rescueCtx, runAVDCommand, *adbPath, os.Stdout); err != nil {
			slog.Error("phone AVD rescue failed", "error", err)
			os.Exit(1)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	client := busclient.New(*kernelWS, manifest, busclient.WithManaged(os.Getenv("VIEWER_MANAGED") == "1"), busclient.WithRequestTimeout(40*time.Second))
	android := &ADB{Path: *adbPath}
	service, err := NewService(client, *stateFile, android, func(deviceID, serial string) streamController {
		return NewPhoneStream(deviceID, serial, *gatewayURL, *adbPath)
	})
	if err != nil {
		slog.Error("phone service initialization failed", "error", err)
		os.Exit(1)
	}
	defer service.Close()
	avd, err := NewAVDManager(service, android, *adbPath, *avdStateFile)
	if err != nil {
		slog.Error("phone AVD manager initialization failed", "error", err)
		os.Exit(1)
	}
	mcp := newMCPManager(service)
	defer mcp.Close()

	for pattern := range map[string]any{
		"viewer.phone:_:state": nil, "viewer.phone:_:watch": nil, "viewer.phone:_:unwatch": nil,
		"viewer.phone:_:control": nil, "viewer.phone:_:input": nil, "viewer.phone:_:action": nil,
		"viewer.phone:_:release": nil, "viewer.phone:_:apps": nil, "viewer.phone:_:screenshot": nil,
		"viewer.phone:_:mcp_status": nil, "viewer.phone:_:mcp_configure": nil,
		"viewer.phone:_:resources": nil, "viewer.phone:_:device_manage": nil,
		"viewer.phone:_:avd_create": nil, "viewer.phone:_:avd_start": nil,
		"viewer.phone:_:avd_stop": nil, "viewer.phone:_:avd_delete": nil,
	} {
		if _, err := client.Subscribe(pattern, func(frame busclient.Frame) { handleRPC(client, service, avd, mcp, frame) }); err != nil {
			slog.Error("phone subscription failed", "pattern", pattern, "error", err)
			os.Exit(1)
		}
	}
	if _, err := client.Subscribe("config:plugins.viewer.phone:config", func(frame busclient.Frame) { handleMCPConfigChange(mcp, frame) }); err != nil {
		slog.Error("phone config subscription failed", "error", err)
		os.Exit(1)
	}
	connectCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	err = client.Connect(connectCtx)
	cancel()
	if err != nil {
		slog.Error("phone bus connection failed", "error", err)
		os.Exit(1)
	}
	defer client.Close()

	configCtx, configCancel := context.WithTimeout(ctx, mcpRPCBudget)
	mcpConfig, configErr := loadMCPConfig(configCtx, client)
	configCancel()
	if configErr != nil {
		slog.Error("load phone MCP config; using defaults", "error", configErr)
		mcpConfig = defaultMCPConfig()
	}
	if err := mcp.Apply(mcpConfig); err != nil {
		slog.Error("start phone MCP servers", "error", err)
	}
	assetCtx, assetCancel := context.WithTimeout(ctx, 45*time.Second)
	if _, err := busclient.PushAssets(assetCtx, client, *frontendDir, map[string]any{"name": "Phone", "icon": "bi-phone", "description": manifest.Description}); err != nil {
		slog.Error("phone frontend asset push failed", "error", err)
	}
	assetCancel()
	service.publishState()
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				service.Maintain()
			}
		}
	}()
	slog.Info("viewer.phone Android backend started", "state_file", *stateFile, "adb", *adbPath)
	<-ctx.Done()
}

func handleRPC(client *busclient.Client, service *Service, avd *AVDManager, mcp *mcpManager, frame busclient.Frame) {
	value, ok := busclient.Object(frame)
	if !ok && !busclient.Cancelled(frame) {
		value = make(map[string]any)
	}
	if busclient.Cancelled(frame) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	channel := frame.Channel
	var result any = map[string]any{"ok": true}
	var err error
	deviceID := stringField(value, "device_id")
	viewerID := stringField(value, "viewer_id")
	switch channel {
	case "viewer.phone:_:state":
		result = service.State()
	case "viewer.phone:_:watch":
		result, err = service.Watch(ctx, deviceID, viewerID, value)
	case "viewer.phone:_:unwatch":
		service.Unwatch(deviceID, viewerID)
	case "viewer.phone:_:control":
		takeover, _ := value["takeover"].(bool)
		result, err = service.HumanControl(deviceID, viewerID, takeover)
	case "viewer.phone:_:input":
		event, _ := value["event"].(map[string]any)
		result, err = service.HumanAction(ctx, deviceID, viewerID, event)
	case "viewer.phone:_:action":
		result, err = service.HumanAction(ctx, deviceID, viewerID, value)
	case "viewer.phone:_:release":
		err = service.ForceRelease(deviceID)
	case "viewer.phone:_:apps":
		result, err = service.DeviceApps(ctx, deviceID)
	case "viewer.phone:_:screenshot":
		result, err = service.Screenshot(ctx, deviceID)
	case "viewer.phone:_:resources":
		result, err = avd.Resources(ctx)
	case "viewer.phone:_:device_manage":
		managed, valid := value["managed"].(bool)
		if !valid {
			err = errorf("invalid_request", "managed must be a boolean")
		} else {
			err = service.SetManaged(deviceID, managed)
		}
	case "viewer.phone:_:avd_create":
		err = avd.Create(ctx, stringField(value, "name"), stringField(value, "package"), stringField(value, "device"))
	case "viewer.phone:_:avd_start":
		err = avd.Start(ctx, stringField(value, "name"))
	case "viewer.phone:_:avd_stop":
		err = avd.Stop(ctx, stringField(value, "name"))
	case "viewer.phone:_:avd_delete":
		err = avd.Delete(ctx, stringField(value, "name"))
	case "viewer.phone:_:mcp_status":
		result = mcp.Status()
	case "viewer.phone:_:mcp_configure":
		result, err = configureMCP(client, mcp, value)
	default:
		err = errorf("invalid_request", "unknown phone RPC %q", channel)
	}
	respond(client, frame, result, err)
}

func respond(client *busclient.Client, frame busclient.Frame, result any, err error) {
	if err == nil {
		if replyErr := busclient.Respond(client, frame, result); replyErr != nil {
			slog.Warn("phone RPC response failed", "error", replyErr)
		}
		return
	}
	code, message := "internal_error", err.Error()
	var phoneErr *Error
	if errors.As(err, &phoneErr) {
		code, message = phoneErr.Code, phoneErr.Message
	}
	if replyErr := busclient.RespondError(client, frame, code, message); replyErr != nil {
		slog.Warn("phone RPC error response failed", "error", replyErr)
	}
}
