package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"viewer/sdk/go/busclient"
)

const (
	mcpConfigNamespace    = "plugins.viewer.phone"
	defaultAgentMCPPort   = 18741
	defaultControlMCPPort = 18742
	mcpRPCBudget          = 10 * time.Second
)

type MCPInstanceConfig struct {
	Enabled bool `json:"enabled"`
	Port    int  `json:"port"`
}

type PhoneMCPConfig struct {
	Agent   MCPInstanceConfig `json:"agent"`
	Control MCPInstanceConfig `json:"control"`
}

type MCPStatus struct {
	Enabled   bool   `json:"enabled"`
	Running   bool   `json:"running"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	URL       string `json:"url,omitempty"`
	LastError string `json:"last_error,omitempty"`
}

func defaultMCPConfig() PhoneMCPConfig {
	return PhoneMCPConfig{Agent: MCPInstanceConfig{Enabled: true, Port: defaultAgentMCPPort}, Control: MCPInstanceConfig{Enabled: false, Port: defaultControlMCPPort}}
}

func normalizeMCPConfig(config PhoneMCPConfig) (PhoneMCPConfig, error) {
	if config.Agent.Port == 0 {
		config.Agent.Port = defaultAgentMCPPort
	}
	if config.Control.Port == 0 {
		config.Control.Port = defaultControlMCPPort
	}
	for _, port := range []int{config.Agent.Port, config.Control.Port} {
		if port < 1 || port > 65535 {
			return config, fmt.Errorf("MCP port must be between 1 and 65535")
		}
	}
	if config.Agent.Enabled && config.Control.Enabled && config.Agent.Port == config.Control.Port {
		return config, fmt.Errorf("Agent and control MCP ports must differ")
	}
	return config, nil
}

func decodeMCPConfig(value any) (PhoneMCPConfig, error) {
	config := defaultMCPConfig()
	if value != nil {
		encoded, err := json.Marshal(value)
		if err != nil {
			return config, err
		}
		if err := json.Unmarshal(encoded, &config); err != nil {
			return config, err
		}
	}
	return normalizeMCPConfig(config)
}

type managedMCPServer struct {
	kind    string
	service *Service
	applyMu sync.Mutex
	mu      sync.Mutex
	config  MCPInstanceConfig
	server  *http.Server
	lastErr string
}

func newManagedMCPServer(kind string, service *Service) *managedMCPServer {
	return &managedMCPServer{kind: kind, service: service}
}

func (s *managedMCPServer) Status() MCPStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := MCPStatus{Enabled: s.config.Enabled, Running: s.server != nil, Host: "127.0.0.1", Port: s.config.Port, LastError: s.lastErr}
	if status.Running {
		status.URL = "http://" + net.JoinHostPort(status.Host, strconv.Itoa(status.Port)) + "/mcp"
	}
	return status
}

func (s *managedMCPServer) setError(err error) {
	s.mu.Lock()
	s.lastErr = err.Error()
	s.mu.Unlock()
}

func (s *managedMCPServer) Apply(config MCPInstanceConfig) error {
	s.applyMu.Lock()
	defer s.applyMu.Unlock()
	if config.Port < 1 || config.Port > 65535 {
		return fmt.Errorf("MCP port must be between 1 and 65535")
	}
	s.mu.Lock()
	unchanged := config == s.config && (config.Enabled && s.server != nil || !config.Enabled && s.server == nil)
	s.mu.Unlock()
	if unchanged {
		return nil
	}
	var replacement *http.Server
	var listener net.Listener
	if config.Enabled {
		address := net.JoinHostPort("127.0.0.1", strconv.Itoa(config.Port))
		var err error
		listener, err = net.Listen("tcp", address)
		if err != nil {
			wrapped := fmt.Errorf("listen %s: %w", address, err)
			s.setError(wrapped)
			return wrapped
		}
		replacement = &http.Server{Handler: &MCPHandler{service: s.service, kind: s.kind}, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	}
	s.mu.Lock()
	previous := s.server
	s.server = replacement
	s.config = config
	s.lastErr = ""
	s.mu.Unlock()
	if replacement != nil {
		go func() {
			slog.Info("phone MCP listening", "kind", s.kind, "address", listener.Addr().String())
			if err := replacement.Serve(listener); err != nil && err != http.ErrServerClosed {
				slog.Error("phone MCP server failed", "kind", s.kind, "error", err)
				s.setError(err)
			}
		}()
	}
	if previous != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = previous.Shutdown(ctx)
		cancel()
	}
	return nil
}

func (s *managedMCPServer) Close() {
	status := s.Status()
	_ = s.Apply(MCPInstanceConfig{Enabled: false, Port: status.Port})
}

type mcpManager struct {
	agent   *managedMCPServer
	control *managedMCPServer
}

func newMCPManager(service *Service) *mcpManager {
	return &mcpManager{agent: newManagedMCPServer("agent", service), control: newManagedMCPServer("control", service)}
}

func (m *mcpManager) Apply(config PhoneMCPConfig) error {
	if err := m.agent.Apply(config.Agent); err != nil {
		return err
	}
	return m.control.Apply(config.Control)
}

func (m *mcpManager) Status() map[string]MCPStatus {
	return map[string]MCPStatus{"agent": m.agent.Status(), "control": m.control.Status()}
}

func (m *mcpManager) Close() {
	m.agent.Close()
	m.control.Close()
}

func loadMCPConfig(ctx context.Context, client *busclient.Client) (PhoneMCPConfig, error) {
	value, err := client.Request(ctx, "config:_:get", map[string]any{"plugin": mcpConfigNamespace, "key": "mcp"}, mcpRPCBudget)
	if err != nil {
		return defaultMCPConfig(), err
	}
	return decodeMCPConfig(value)
}

func handleMCPConfigChange(manager *mcpManager, frame busclient.Frame) {
	value, ok := busclient.Object(frame)
	if !ok {
		return
	}
	config, err := decodeMCPConfig(value["mcp"])
	if err != nil {
		slog.Error("invalid phone MCP config", "error", err)
		return
	}
	if err := manager.Apply(config); err != nil {
		slog.Error("reload phone MCP servers", "error", err)
	}
}

func configureMCP(client *busclient.Client, manager *mcpManager, value map[string]any) (map[string]MCPStatus, error) {
	config, err := decodeMCPConfig(value)
	if err != nil {
		return manager.Status(), err
	}
	previous := manager.Status()
	if err := manager.Apply(config); err != nil {
		return manager.Status(), err
	}
	ctx, cancel := context.WithTimeout(context.Background(), mcpRPCBudget)
	defer cancel()
	if _, err := client.Request(ctx, "config:_:set", map[string]any{"plugin": mcpConfigNamespace, "key": "mcp", "value": config}, mcpRPCBudget); err != nil {
		_ = manager.Apply(PhoneMCPConfig{Agent: MCPInstanceConfig{Enabled: previous["agent"].Enabled, Port: previous["agent"].Port}, Control: MCPInstanceConfig{Enabled: previous["control"].Enabled, Port: previous["control"].Port}})
		return manager.Status(), err
	}
	return manager.Status(), nil
}
