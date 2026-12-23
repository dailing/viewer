package chat

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"viewer/internal/agentdriver"
	"viewer/sdk/go/busclient"
)

func defaultAgents() map[string]string {
	return map[string]string{"hermes": "viewer.agent-hermes", "codex-app-server": "viewer.agent-codex", "opencode": "viewer.agent-opencode", "claude": "viewer.agent-claude", "pi": "viewer.agent-pi"}
}

func pluginFromChannel(channel string) string {
	if index := strings.IndexByte(channel, ':'); index >= 0 {
		return channel[:index]
	}
	return ""
}

func (p *Plugin) handleAgentBusFrame(frame busclient.Frame) {
	switch {
	case strings.HasSuffix(frame.Channel, ":_:catalog"):
		p.trackCatalog(frame)
	case strings.HasSuffix(frame.Channel, ":_:event"):
		p.handleAgentEvent(frame)
	case strings.HasSuffix(frame.Channel, ":_:turn-ended"):
		p.handleAgentTurnEnded(frame)
	}
}

func (p *Plugin) trackCatalog(frame busclient.Frame) {
	pluginID := pluginFromChannel(frame.Channel)
	var catalog agentdriver.Catalog
	if frame.Value != nil && decodeInto(frame.Value, &catalog) == nil && catalog.Agent != "" {
		p.mu.Lock()
		p.catalogs[pluginID] = catalog
		p.mu.Unlock()
	} else {
		p.mu.Lock()
		delete(p.catalogs, pluginID)
		p.mu.Unlock()
	}
}

func (p *Plugin) handleAgentCatalog(frame busclient.Frame) {
	p.mu.Lock()
	result := make([]map[string]any, 0, len(p.agents))
	agentIDs := make([]string, 0, len(p.agents))
	for agentID := range p.agents {
		agentIDs = append(agentIDs, agentID)
	}
	sort.Strings(agentIDs)
	for _, agentID := range agentIDs {
		pluginID := p.agents[agentID]
		catalog, online := p.catalogs[pluginID]
		item := map[string]any{"agent": agentID, "plugin_id": pluginID, "online": online, "providers": []agentdriver.ProviderCatalog{}}
		if online {
			item["providers"] = catalog.Providers
		}
		result = append(result, item)
	}
	p.mu.Unlock()
	p.reply(frame, result, nil)
}

// handleAgentCatalogRefresh is the on-demand protocol-discovery trigger: the
// chat manager calls it when it opens (there is no periodic discovery
// anywhere). It fans out <plugin>:_:catalog-refresh to every agent plugin in
// parallel; each plugin re-runs wire-protocol discovery (ACP session/new
// models/configOptions, codex model/list) and re-publishes its retained
// catalog mailbox. Successful responses are adopted directly so the reply is
// fresh even before the mailbox frames land; failed plugins keep their
// previous catalog. The reply has the same shape as handleAgentCatalog.
func (p *Plugin) handleAgentCatalogRefresh(frame busclient.Frame) {
	p.mu.Lock()
	targets := make([]string, 0, len(p.agents))
	seen := map[string]bool{}
	for _, pluginID := range p.agents {
		if pluginID != "" && !seen[pluginID] {
			seen[pluginID] = true
			targets = append(targets, pluginID)
		}
	}
	p.mu.Unlock()
	type refreshResult struct {
		pluginID string
		catalog  agentdriver.Catalog
	}
	results := make(chan refreshResult, len(targets))
	var wg sync.WaitGroup
	for _, pluginID := range targets {
		wg.Add(1)
		go func(pluginID string) {
			defer wg.Done()
			value, err := p.client.Request(p.ctx, pluginID+":_:catalog-refresh", map[string]any{}, 45*time.Second)
			if err != nil {
				log.Printf("viewer-chat catalog refresh failed plugin=%s: %v", pluginID, err)
				return
			}
			var catalog agentdriver.Catalog
			if decodeInto(value, &catalog) != nil || catalog.Agent == "" {
				return
			}
			results <- refreshResult{pluginID: pluginID, catalog: catalog}
		}(pluginID)
	}
	wg.Wait()
	close(results)
	p.mu.Lock()
	for result := range results {
		p.catalogs[result.pluginID] = result.catalog
	}
	p.mu.Unlock()
	p.handleAgentCatalog(frame)
}

func (p *Plugin) handleAgentEvent(frame busclient.Frame) {
	var update agentdriver.EventFrame
	if decodeInto(frame.Value, &update) != nil || update.SessionID == "" || update.TurnID == "" {
		return
	}
	pluginID := pluginFromChannel(frame.Channel)
	p.mu.Lock()
	var current *runtime
	for _, item := range p.runtimes {
		if item.pluginID == pluginID && item.activeTurn == update.TurnID {
			current = item
			break
		}
	}
	if current == nil {
		p.mu.Unlock()
		return
	}
	current.sawEvent = true
	turnID, roleID, roleName, provider := update.TurnID, current.roleID, current.roleName, current.providerKey
	target := current.target
	p.mu.Unlock()
	occurredAt := nowMillis()
	taskID, _ := p.taskForTurn(turnID)
	event := &TurnEvent{ID: newID(), ChatID: chatIDForTurn(p, turnID), TaskID: taskID, TurnID: turnID, RoleID: roleID, Provider: provider, SessionID: update.SessionID, Seq: update.Seq, Kind: fallback(update.Kind, "unknown"), RawJSON: update.RawJSON, OccurredAt: occurredAt}
	if err := p.store.addTurnEvent(event); err != nil {
		log.Printf("viewer-chat raw event persistence failed turn_id=%s provider=%s kind=%s: %v", turnID, provider, update.Kind, err)
	} else {
		if update.Usage != nil {
			usage := &AgentTokenUsage{ID: newID(), EventID: event.ID, ChatID: event.ChatID, TaskID: taskID, TurnID: turnID,
				Provider: provider, InputTokens: update.Usage.InputTokens, CachedInputTokens: update.Usage.CachedInputTokens,
				CacheWriteInputTokens: update.Usage.CacheWriteInputTokens, OutputTokens: update.Usage.OutputTokens,
				ReasoningOutputTokens: update.Usage.ReasoningOutputTokens, TotalTokens: update.Usage.TotalTokens, OccurredAt: occurredAt}
			if turn, turnErr := p.store.turn(turnID); turnErr == nil && turn != nil {
				usage.Agent, usage.Provider, usage.Model = fallback(target.Agent, turn.Agent), fallback(target.Provider, turn.Provider), fallback(target.Model, turn.Model)
			}
			if err := p.store.db.Create(usage).Error; err != nil {
				log.Printf("viewer-chat token usage persistence failed turn_id=%s event_id=%s: %v", turnID, event.ID, err)
			}
		}
		block := &MessageBlock{ID: newID(), EventID: event.ID, ChatID: event.ChatID, TaskID: taskID, TurnID: turnID, Kind: update.Block.Kind, Text: update.Block.Text, Payload: update.Block.Payload, OccurredAt: occurredAt}
		if block.Kind == "" {
			block.Kind = agentdriver.KindOther
		}
		if block.Payload == "" {
			block.Payload = "{}"
		}
		// Streaming kinds (agent_text/thinking) arrive as many tiny deltas;
		// merge consecutive same-kind deltas into one open block per segment so
		// the frontend renders one activity row, not one row per chunk. A
		// different kind seals the segment; the next delta opens a new block.
		streaming := block.Kind == agentdriver.KindAgentText || block.Kind == agentdriver.KindThinking
		// Tool-call lifecycle updates and Codex command output deltas carry a
		// stable activity id. Merge each lifecycle into the block opened by the
		// initial call so the timeline shows one row per call/command.
		activityID := payloadString(block.Payload, "tool_call_id")
		if activityID == "" {
			activityID = payloadString(block.Payload, "activity_id")
		}
		if activityID != "" {
			activityID = block.Kind + ":" + activityID
		}
		p.mu.Lock()
		open := p.openBlock[turnID]
		merge := streaming && open != nil && open.Kind == block.Kind
		if open != nil && !merge {
			delete(p.openBlock, turnID)
		}
		if merge {
			open.Text += block.Text
			block = open
		} else if streaming {
			p.openBlock[turnID] = block
		}
		toolMerge := false
		if activityID != "" {
			calls := p.openToolCalls[turnID]
			if calls == nil {
				calls = map[string]*MessageBlock{}
				p.openToolCalls[turnID] = calls
			}
			if existing := calls[activityID]; existing != nil {
				existing.Text = mergeBlockText(existing.Text, block.Text)
				existing.Payload = mergeBlockPayload(existing.Payload, block.Payload)
				block = existing
				toolMerge = true
			} else {
				calls[activityID] = block
			}
		}
		p.mu.Unlock()
		var err error
		switch {
		case merge:
			err = p.store.updateMessageBlockText(block.ID, block.Text)
		case toolMerge:
			err = p.store.updateMessageBlock(block.ID, block.Text, block.Payload)
		default:
			err = p.store.addMessageBlock(block)
		}
		if err != nil {
			log.Printf("viewer-chat message block persistence failed event_id=%s: %v", event.ID, err)
		} else {
			payload := block.payload()
			payload["role_id"] = roleID
			payload["role_name"] = roleName
			p.publish("chat:"+block.ChatID+":block", payload)
		}
	}
	if update.Block.Kind == agentdriver.KindAgentText && update.Block.Text != "" {
		// Deltas aggregate into one open message per segment: append while no
		// non-text block intervenes, keep created_at at first-chunk time.
		p.mu.Lock()
		open, exists := p.openText[turnID]
		if !exists {
			open = &Message{ID: newID(), ChatID: event.ChatID, TaskID: taskID, TurnID: turnID, Role: "assistant", SenderFrom: "role", RoleID: roleID, RoleName: roleName, CreatedAt: occurredAt}
			p.openText[turnID] = open
		}
		open.Text += update.Block.Text
		message := *open
		p.mu.Unlock()
		var err error
		if exists {
			err = p.store.updateMessageText(message.ID, message.Text)
		} else {
			err = p.store.addMessage(&message)
		}
		if err == nil {
			if task, ok := p.taskForTurn(turnID); ok {
				p.publishMessage(&message, task)
			} else {
				p.publishMessage(&message)
			}
		}
	} else if update.Block.Kind != agentdriver.KindAgentText {
		// A non-text block seals the current text segment; the next delta opens a new one.
		p.mu.Lock()
		delete(p.openText, turnID)
		p.mu.Unlock()
	}
}

// payloadString reads one string field from a JSON payload object; malformed
// payloads yield "".
func payloadString(payload, key string) string {
	var value map[string]any
	if json.Unmarshal([]byte(payload), &value) != nil {
		return ""
	}
	text, _ := value[key].(string)
	return text
}

// mergeBlockText keeps the first non-empty text (the tool label stays stable
// across status updates); the update's text is only adopted when the existing
// block has none.
func mergeBlockText(existing, update string) string {
	if existing != "" {
		return existing
	}
	return update
}

// mergeBlockPayload overlays the update's non-empty fields onto the existing
// payload, so a status-only update can't erase the call's name or arguments.
func mergeBlockPayload(existing, update string) string {
	var base, overlay map[string]any
	if json.Unmarshal([]byte(existing), &base) != nil {
		return update
	}
	if json.Unmarshal([]byte(update), &overlay) != nil {
		return existing
	}
	for key, value := range overlay {
		switch typed := value.(type) {
		case nil:
			continue
		case string:
			if typed == "" {
				continue
			}
		}
		// Streaming command output is additive. The completed Codex item sends
		// the authoritative aggregated output and marks it complete, replacing
		// the already-appended deltas to avoid duplication.
		if key == "output" {
			incoming, incomingOK := value.(string)
			complete, _ := overlay["output_complete"].(bool)
			if previous, previousOK := base[key].(string); incomingOK && previousOK && !complete {
				base[key] = previous + incoming
				continue
			}
		}
		base[key] = value
	}
	encoded, err := json.Marshal(base)
	if err != nil {
		return existing
	}
	return string(encoded)
}

// runningChatIDs returns the deduplicated, sorted ids of chats with at
// least one in-flight turn or one background hold (a line whose turn ended
// while its background processes still run); chats:list exposes it so the
// frontend Dock can mark those chats with a running dot even after a full
// reload.
func (p *Plugin) runningChatIDs() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	seen := map[string]bool{}
	result := []string{}
	for key, current := range p.runtimes {
		if current.activeTurn == "" {
			continue
		}
		chatID := strings.SplitN(key, "\x00", 2)[0]
		if !seen[chatID] {
			seen[chatID] = true
			result = append(result, chatID)
		}
	}
	for key := range p.background {
		chatID := strings.SplitN(key, "\x00", 2)[0]
		if !seen[chatID] {
			seen[chatID] = true
			result = append(result, chatID)
		}
	}
	sort.Strings(result)
	return result
}

// runningTurns returns one entry per in-flight turn of a chat, carrying the
// owning role. chats:list exposes it when a chat_id filter is present so the
// pane can bind each turn box's running state — and target a stop at one
// specific turn — even after a full reload.
func (p *Plugin) runningTurns(chatID string) []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	seen := map[string]bool{}
	result := []map[string]any{}
	for key, current := range p.runtimes {
		if current.activeTurn == "" || (chatID != "" && !strings.HasPrefix(key, chatID+"\x00")) || seen[current.activeTurn] {
			continue
		}
		seen[current.activeTurn] = true
		result = append(result, map[string]any{"turn_id": current.activeTurn, "role_id": current.roleID, "role_name": current.roleName, "task_id": p.turnTasks[current.activeTurn]})
	}
	sort.Slice(result, func(i, j int) bool { return result[i]["turn_id"].(string) < result[j]["turn_id"].(string) })
	return result
}

func (p *Plugin) runningTaskTurns(taskID string) []map[string]any {
	result := []map[string]any{}
	for _, turn := range p.runningTurns("") {
		if turn["task_id"] == taskID {
			result = append(result, turn)
		}
	}
	return result
}

func chatIDForTurn(p *Plugin, turnID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, current := range p.runtimes {
		if current.activeTurn == turnID {
			return strings.SplitN(key, "\x00", 2)[0]
		}
	}
	return ""
}

func (p *Plugin) handleAgentTurnEnded(frame busclient.Frame) {
	var update agentdriver.TurnEndedFrame
	if decodeInto(frame.Value, &update) != nil || update.TurnID == "" {
		return
	}
	pluginID := pluginFromChannel(frame.Channel)
	p.mu.Lock()
	delete(p.openText, update.TurnID)
	delete(p.openBlock, update.TurnID)
	delete(p.openToolCalls, update.TurnID)
	for _, current := range p.runtimes {
		if current.pluginID == pluginID && current.activeTurn == update.TurnID && current.ended != nil {
			select {
			case current.ended <- turnEnd{reason: fallback(update.StopReason, "end_turn"), err: update.Error, hadEvents: current.sawEvent}:
			default:
			}
			break
		}
	}
	p.mu.Unlock()
}

type resolvedCandidate struct {
	target   agentdriver.Target
	pluginID string
}

func (p *Plugin) resolveCandidates(chat Chat, workspace Workspace, role SuperRole) ([]resolvedCandidate, error) {
	policyID := role.RoutingPolicyID
	if override := decodeStringMap(chat.RoleRoutingOverridesJSON)[role.ID]; override != "" {
		policyID = override
	}
	if policyID == "" {
		policyID = workspace.DefaultRoutingPolicyID
	}
	var policy *RoutingPolicyConfig
	for index := range workspace.RoutingPolicies {
		if workspace.RoutingPolicies[index].ID == policyID {
			policy = &workspace.RoutingPolicies[index]
			break
		}
	}
	configs := []RoutingCandidateConfig{}
	maxAttempts := 1
	if policy != nil {
		if !policy.Enabled {
			return nil, errors.New("routing policy is disabled")
		}
		configs = policy.Candidates
		if policy.AutoFailover {
			maxAttempts = policy.MaxAttempts
			if maxAttempts <= 0 {
				maxAttempts = 1
			}
		}
	} else {
		return nil, errors.New("role has no routing policy")
	}
	result := []resolvedCandidate{}
	for _, candidate := range configs {
		if !candidate.Enabled {
			continue
		}
		agentID := strings.TrimSpace(candidate.AgentID)
		if agentID == "" {
			agentID = strings.TrimSpace(candidate.TargetID)
		}
		p.mu.Lock()
		pluginID := p.agents[agentID]
		_, online := p.catalogs[pluginID]
		p.mu.Unlock()
		if pluginID == "" || !online {
			continue
		}
		parameters := candidate.Parameters
		if parameters == nil {
			parameters = map[string]any{}
		}
		result = append(result, resolvedCandidate{target: agentdriver.Target{Agent: agentID, Provider: candidate.ProviderID, Model: candidate.ModelID, Parameters: parameters}, pluginID: pluginID})
		if len(result) >= maxAttempts {
			break
		}
	}
	if len(result) == 0 {
		return nil, errors.New("no enabled online routing candidate")
	}
	return result, nil
}

func candidateKey(target agentdriver.Target) string { return target.Agent + "/" + target.Provider }

func candidateProfile(target agentdriver.Target) string {
	value := struct {
		Model      string         `json:"model"`
		Parameters map[string]any `json:"parameters"`
	}{target.Model, target.Parameters}
	encoded, err := json.Marshal(value)
	if err != nil {
		return target.Model
	}
	return string(encoded)
}

// ensureBusRuntime starts or reuses the Task/Role agent session. An explicit
// resumeID continues the source Turn (including across new_each_run); otherwise
// the persisted RoleSession is reused when its provider profile and cwd match.
func (p *Plugin) ensureBusRuntime(ctx context.Context, chat Chat, taskID string, role SuperRole, candidate resolvedCandidate, turnID, key string, forceNew bool, resumeID string) (*runtime, bool, error) {
	effectiveCWD := chat.Root
	if role.CWD != "" {
		if filepath.IsAbs(role.CWD) {
			effectiveCWD = role.CWD
		} else {
			effectiveCWD = filepath.Join(chat.Root, role.CWD)
		}
	}
	absolute, err := filepath.Abs(effectiveCWD)
	if err != nil {
		return nil, false, err
	}
	providerKey := candidateKey(candidate.target)
	profile := candidateProfile(candidate.target)
	p.mu.Lock()
	existing := p.runtimes[key]
	if forceNew && existing != nil {
		// One-shot new-session request: drop the in-memory runtime so the
		// start below creates a fresh agent session. The old session stays
		// resident inside the agent plugin (no close RPC exists; user-facing
		// resources are never auto-reaped).
		delete(p.runtimes, key)
		existing = nil
	}
	if existing != nil && existing.pluginID == candidate.pluginID && existing.providerKey == providerKey && existing.profile == profile && existing.cwd == absolute && (role.SessionPolicy != "new_each_run" || resumeID != "") && (resumeID == "" || existing.sessionID == resumeID) {
		p.mu.Unlock()
		return existing, false, nil
	}
	p.mu.Unlock()
	requested := ""
	switch {
	case resumeID != "" && !forceNew:
		// Continue the source Turn's session. A fresh retry after a stale
		// session refusal drops the pin and starts new.
		requested = resumeID
	default:
		state, err := p.store.roleSession(chat.ID, taskID, role.ID)
		if err != nil {
			return nil, false, err
		}
		if !forceNew && role.SessionPolicy != "new_each_run" && state != nil && state.Provider == providerKey && state.ProviderProfile == profile && state.CWD == absolute {
			requested = state.ProviderSessionID
		}
	}
	value, err := p.client.Request(ctx, candidate.pluginID+":_:start", map[string]any{"cwd": absolute, "target": candidate.target, "session_id": requested, "turn_id": turnID}, 30*time.Second)
	if err != nil {
		return nil, false, err
	}
	var started struct {
		SessionID string `json:"session_id"`
		Resumed   bool   `json:"resumed"`
	}
	if err = decodeInto(value, &started); err != nil || started.SessionID == "" {
		return nil, false, errors.New("agent start returned no session_id")
	}
	current := &runtime{sessionID: started.SessionID, profile: profile, cwd: absolute, roleID: role.ID, roleName: role.Name, pluginID: candidate.pluginID, providerKey: providerKey, target: candidate.target, ended: make(chan turnEnd, 1)}
	if resumeID == "" {
		if err = p.store.saveRoleSession(&RoleSession{ChatID: chat.ID, TaskID: taskID, RoleID: role.ID, Provider: providerKey, ProviderProfile: profile, ProviderSessionID: started.SessionID, CWD: absolute, UpdatedAt: nowMillis()}); err != nil {
			return nil, false, err
		}
	}
	p.mu.Lock()
	p.runtimes[key] = current
	p.mu.Unlock()
	return current, !started.Resumed, nil
}

func (p *Plugin) promptBus(ctx context.Context, current *runtime, turnID, text string) (turnEnd, error) {
	for {
		select {
		case <-current.ended:
		default:
			goto drained
		}
	}
drained:
	if _, err := p.client.Request(ctx, current.pluginID+":_:prompt", map[string]any{"session_id": current.sessionID, "turn_id": turnID, "text": text}, 30*time.Second); err != nil {
		return turnEnd{reason: "error"}, err
	}
	select {
	case end := <-current.ended:
		return end, nil
	case <-ctx.Done():
		return turnEnd{reason: "error"}, ctx.Err()
	}
}
