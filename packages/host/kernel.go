package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	"github.com/antu58/paico/packages/canvas"
	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

type RuntimeFailure struct {
	HistoryTokens int                      `json:"history_tokens,omitempty"`
	Code          string                   `json:"code"`
	Stage         string                   `json:"stage"`
	ExitCode      *int                     `json:"exit_code"`
	ToolKind      string                   `json:"tool_kind"`
	Diagnostics   *protocol.CLIDiagnostics `json:"diagnostics"`
}

func (f RuntimeFailure) Error() string { return f.Code }

// Run receives no socket, account credential, executable name or Worker capability.
type Runtime struct {
	MaxContextBytes int
	Web             *WebTools
	Search          func(context.Context, protocol.TurnEngine, protocol.ToolCallPayload) protocol.ToolResultPayload
	Invalidate      func(bot, session string)
	ContainsSecret  func(string) bool
	Ready           func(protocol.TurnEngine) bool
	Run             func(context.Context, protocol.TurnStartPayload, string, *protocol.TokenUsage, func(string), func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error)
}
type reservation struct {
	frame protocol.Message
	offer protocol.TurnOfferPayload
}
type localTurn struct {
	body        *contextBody
	contextSize int
	isolated    bool
	memory      *memoryTurn
	ctx         context.Context
	frame       protocol.Message
	cancel      context.CancelFunc
	tool        chan protocol.ToolResultPayload
	finished    bool
}
type Kernel struct {
	ctx              context.Context
	stop             context.CancelFunc
	wg               sync.WaitGroup
	mu               sync.Mutex
	root, generation string
	runtime          Runtime
	send             func(protocol.Message) error
	config           protocol.HostSyncPayload
	stores           map[string]*primary
	prepared         map[string]*primary
	setups           map[string]context.CancelFunc
	offers           map[string]reservation
	turns            map[string]*localTurn
	nightly          map[string]*upkeep
	draining         bool
	seatDrain        bool
}

func nonce() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func hostRoot(state, service, user, node string) string {
	return filepath.Join(state, "hosts", checksum(service+"\x00"+user+"\x00"+node))
}
func NewKernel(ctx context.Context, state, service, user, node, generation string, rt Runtime, send func(protocol.Message) error) (*Kernel, error) {
	root := hostRoot(state, service, user, node)
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	k := &Kernel{ctx: ctx, stop: cancel, root: root, generation: generation, runtime: rt, send: send, stores: map[string]*primary{}, prepared: map[string]*primary{}, setups: map[string]context.CancelFunc{}, offers: map[string]reservation{}, turns: map[string]*localTurn{}, nightly: map[string]*upkeep{}}
	k.wg.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				k.night(time.Now())
			}
		}
	})
	return k, nil
}

func (k *Kernel) SeatDrain(active bool) {
	k.mu.Lock()
	k.seatDrain = active
	k.mu.Unlock()
}

// Already accepted offers can still start. A turn remains active through
// TurnCommitted, including any tool approval and memory commit.
func (k *Kernel) ActiveTurns(drain bool) int {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.draining = k.draining || drain
	count := len(k.turns) + len(k.setups)
	now := time.Now()
	for _, r := range k.offers {
		if now.Before(r.offer.Deadline) {
			count++
		}
	}
	for _, n := range k.nightly {
		if now.Before(n.deadline) {
			count++
		}
	}
	return count
}

func (k *Kernel) Close() {
	k.stop()
	k.wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	k.invalidate("", "")
	clear(k.turns)
	clear(k.offers)
	for _, p := range k.stores {
		p.close()
	}
	for _, p := range k.prepared {
		p.close()
	}
}
func marshal(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

var errHostFrameTooLarge = errors.New("host frame too large")

func (k *Kernel) reply(m protocol.Message, kind string, v any) error {
	payload, err := protocol.MarshalHost(v)
	if err != nil {
		return err
	}
	frame := protocol.Message{Type: kind, RequestID: m.RequestID, ContextReceipt: m.ContextReceipt, ConnectionID: k.generation, BotID: m.BotID, HostEpoch: m.HostEpoch, SessionID: m.SessionID, TurnID: m.TurnID, Payload: payload}
	if !frame.FitsHostFrame() {
		return errHostFrameTooLarge
	}
	return k.send(frame)
}
func sameTurn(x, y protocol.Message) bool {
	return x.BotID == y.BotID && x.HostEpoch == y.HostEpoch && x.SessionID == y.SessionID && x.TurnID == y.TurnID && x.RequestID == y.RequestID
}

func memoryFailureReason(err error) string {
	reason := "storage"
	switch {
	case errors.Is(err, os.ErrNotExist):
		reason = "missing"
	case errors.Is(err, os.ErrPermission):
		reason = "permission"
	case errors.Is(err, os.ErrInvalid):
		reason = "invalid"
	case errors.Is(err, os.ErrExist):
		reason = "exists"
	case errors.Is(err, errPrimaryLocked):
		reason = "locked"
	case errors.Is(err, errConflict):
		reason = "conflict"
	case errors.Is(err, errSensitiveMemory):
		reason = "sensitive"
	}
	return reason
}

func memoryOpenFailure(bot, turn string, err error) {
	log.Printf("event=memory_open_failed bot_id=%s turn_id=%s reason=%s error=%T", bot, turn, memoryFailureReason(err), err)
}

// Sync and night checks share the warning budget, never the read result.
func (p *primary) checkedMeta(bot string) (metadata, error) {
	m, err := p.meta()
	if err != nil {
		reason := memoryFailureReason(err)
		if time.Since(p.metaWarnings[reason]) >= time.Minute {
			if p.metaWarnings == nil {
				p.metaWarnings = make(map[string]time.Time)
			}
			p.metaWarnings[reason] = time.Now()
			log.Printf("event=memory_metadata_failed bot_id=%s reason=%s", bot, reason)
		}
	}
	return m, err
}

func (k *Kernel) sync(m protocol.Message) {
	var cfg protocol.HostSyncPayload
	if json.Unmarshal(m.Payload, &cfg) != nil || cfg.Bots == nil {
		return
	}
	k.config = cfg
	for bot := range k.nightly {
		k.stopNight(bot)
	}
	state := protocol.HostStatePayload{RuntimeReady: k.runtime.Run != nil, Bots: []protocol.HostBotState{}}
	next := map[string]*primary{}
	zone, _ := time.LoadLocation(cfg.Timezone)
	for _, b := range cfg.Bots {
		if !workerID.MatchString(b.ID) || b.HostEpoch <= 0 {
			continue
		}
		p := k.stores[b.ID]
		if p == nil {
			p = k.prepared[b.ID]
			delete(k.prepared, b.ID)
		}
		if p == nil {
			var err error
			p, err = openPrimary(k.root, b.ID, b.HostEpoch, false)
			if err != nil && workerID.MatchString(b.SetupAttempt) {
				p, err = openPrimary(k.root, b.ID, b.HostEpoch, true)
			}
			if err != nil {
				memoryOpenFailure(b.ID, "", err)
			}
		}
		status := "storage_unavailable"
		if p != nil && p.epoch == b.HostEpoch && p.available() {
			p.mu.Lock()
			p.zone = zone
			if k.stores[b.ID] == nil {
				p.unsafe = k.runtime.ContainsSecret
			}
			p.mu.Unlock()
			if p.syncAgents() == nil && p.syncSoul(b.Soul) == nil {
				next[b.ID] = p
				status = "ready"
			} else if k.stores[b.ID] == nil {
				p.close()
			}
		} else if p != nil && k.stores[b.ID] == nil {
			p.close()
		}
		row := protocol.HostBotState{ID: b.ID, HostEpoch: b.HostEpoch, State: status}
		if status == "ready" {
			if meta, err := p.checkedMeta(b.ID); err == nil && meta.Change != nil {
				row.MemoryUpdatedAt = &meta.Change.At
			}
		}
		state.Bots = append(state.Bots, row)
	}
	for id, p := range k.stores {
		if next[id] == nil {
			k.invalidate(id, "")
			p.close()
		}
	}
	for id, t := range k.turns {
		if next[t.frame.BotID] == nil {
			t.cancel()
			delete(k.turns, id)
		}
	}
	for id, cancel := range k.setups {
		if next[id] == nil {
			cancel()
			delete(k.setups, id)
		}
	}
	k.stores = next
	for _, id := range cfg.Cleanup {
		if !workerID.MatchString(id) || k.prepared[id] != nil || slices.ContainsFunc(cfg.Bots, func(b protocol.HostAssignment) bool { return b.ID == id }) {
			continue
		}
		if os.RemoveAll(filepath.Join(k.root, id)) == nil {
			state.Cleaned = append(state.Cleaned, id)
		}
	}
	k.reply(m, protocol.HostState, state)
	k.nightLocked(time.Now())
}

func (k *Kernel) invalidate(bot, session string) {
	if k.runtime.Invalidate != nil {
		k.runtime.Invalidate(bot, session)
	}
}
func (k *Kernel) Handle(m protocol.Message) bool {
	switch m.Type {
	case protocol.HostInvalidate, protocol.HostSync, protocol.PaiSetup, protocol.PaiPrepare, protocol.TurnOffer, protocol.TurnStart, protocol.TurnContext, protocol.TurnCancel, protocol.HostToolResult, protocol.TurnCommitted, protocol.UpkeepResult:
	default:
		return false
	}
	if m.ConnectionID != k.generation || !workerID.MatchString(m.RequestID) || !m.FitsHostFrame() {
		return true
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ctx.Err() != nil {
		return true
	}
	if m.Type == protocol.HostInvalidate {
		// Upkeep combines evidence across this Pai's sessions. The result is
		// indivisible, but a foreground draft belongs to exactly one session.
		targeted := m.BotID != "" && m.SessionID != ""
		if targeted {
			if k.nightly[m.BotID] != nil {
				log.Print("event=memory_upkeep_skip reason=session_invalidated")
				k.stopNight(m.BotID)
			}
			for id, r := range k.offers {
				if r.frame.BotID == m.BotID && r.frame.SessionID == m.SessionID {
					delete(k.offers, id)
				}
			}
		}
		k.invalidate(m.BotID, m.SessionID)
		for id, t := range k.turns {
			if m.BotID != "" && m.BotID != t.frame.BotID || m.SessionID != "" && m.SessionID != t.frame.SessionID {
				continue
			}
			if t.body != nil {
				k.rejectBody(t, protocol.CodeHostChanged)
			} else if targeted {
				t.cancel()
				delete(k.turns, id)
			}
		}
		return true
	}
	if m.Type == protocol.HostSync {
		k.sync(m)
		return true
	}
	if !workerID.MatchString(m.BotID) {
		return true
	}
	if m.Type == protocol.PaiPrepare {
		ready := protocol.PaiPreparedPayload{Code: protocol.CodeHostStorageUnavailable}
		if m.HostEpoch == 1 && k.runtime.Ready(protocol.TurnEngine{}) {
			if p, err := openPrimary(k.root, m.BotID, 1, true); err != nil {
				memoryOpenFailure(m.BotID, "", err)
			} else {
				k.prepared[m.BotID] = p
				ready = protocol.PaiPreparedPayload{OK: true}
				time.AfterFunc(30*time.Second, func() {
					k.mu.Lock()
					defer k.mu.Unlock()
					if k.ctx.Err() == nil && k.prepared[m.BotID] == p {
						delete(k.prepared, m.BotID)
						p.close()
					}
				})
			}
		} else {
			ready.Code = protocol.CodeHostAgentUnavailable
		}
		k.reply(m, protocol.PaiPrepared, ready)
		return true
	}
	p := k.stores[m.BotID]
	if m.Type == protocol.PaiSetup {
		k.startSetup(m, p)
		return true
	}
	if p == nil || p.epoch != m.HostEpoch {
		return true
	}
	switch m.Type {
	case protocol.UpkeepResult:
		k.applyNight(m, p)
	case protocol.TurnOffer:
		if k.draining || k.seatDrain {
			k.reply(m, protocol.TurnReady, protocol.TurnReadyPayload{Code: protocol.CodeHostInitializing})
			return true
		}
		var o protocol.TurnOfferPayload
		now := time.Now()
		for id, r := range k.offers {
			if now.After(r.offer.Deadline) {
				delete(k.offers, id)
			}
		}
		if !p.available() {
			k.reply(m, protocol.TurnReady, protocol.TurnReadyPayload{Code: protocol.CodeHostStorageUnavailable})
			return true
		}
		valid := json.Unmarshal(m.Payload, &o) == nil && (o.Mode == "direct" || o.Mode == "queue" || o.Mode == "interrupt" || o.Mode == "internal") && workerID.MatchString(m.TurnID) && workerID.MatchString(m.SessionID) && workerID.MatchString(o.MessageID) && o.Deadline.After(now) && !o.Deadline.After(now.Add(2*protocol.TurnOfferTimeout)) && len(k.offers) < 128 && k.runtime.Ready(o.TurnEngine)
		if valid {
			k.offers[m.RequestID] = reservation{m, o}
			k.stopNight(m.BotID)
		}
		answer := protocol.TurnReadyPayload{OK: valid}
		if valid {
			answer.MaxContextBytes = k.contextLimit()
		}
		if !valid {
			answer.Code = protocol.CodeHostAgentUnavailable
		}
		k.reply(m, protocol.TurnReady, answer)
	case protocol.TurnStart:
		var data protocol.TurnStartPayload
		r, ok := k.offers[m.RequestID]
		if !ok || !sameTurn(m, r.frame) || k.turns[m.TurnID] != nil || json.Unmarshal(m.Payload, &data) != nil || data.TurnEngine != r.offer.TurnEngine {
			return true
		}
		delete(k.offers, m.RequestID)
		if time.Now().After(r.offer.Deadline) || !k.runtime.Ready(data.TurnEngine) || data.ExpiresAt.Before(time.Now()) || !validCanvasInput(data) {
			k.finish(m, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: protocol.CodeHostTimeout, Stage: "setup"}, "")
			return true
		}
		ctx, cancel := context.WithDeadline(k.ctx, data.ExpiresAt)
		t := &localTurn{ctx: ctx, frame: m, cancel: cancel, tool: make(chan protocol.ToolResultPayload, 1)}
		t.frame.Payload = nil
		t.isolated = protocol.IsolatedQuestion(data.Origin)
		k.turns[m.TurnID] = t
		context.AfterFunc(ctx, func() {
			k.mu.Lock()
			defer k.mu.Unlock()
			if k.turns[m.TurnID] == t {
				if t.body != nil && k.ctx.Err() == nil {
					k.rejectBody(t, protocol.CodeHostTimeout)
					return
				}
				if !t.isolated {
					k.invalidate(m.BotID, m.SessionID)
				}
				delete(k.turns, m.TurnID)
			}
		})
		if data.BodyFollows {
			if k.contextLimit() == 0 || !k.hasContextRoom(t, 0) {
				k.rejectBody(t, protocol.CodeHostContextCapacity)
				return true
			}
			t.body = &contextBody{engine: data.TurnEngine, origin: data.Origin, expires: data.ExpiresAt}
		} else {
			k.startRuntime(t, p, data)
		}
	default:
		t := k.turns[m.TurnID]
		if t == nil || !sameTurn(m, t.frame) {
			return true
		}
		switch m.Type {
		case protocol.TurnContext:
			k.acceptContext(t, p, m)
		case protocol.HostToolResult:
			if t.body != nil {
				return true
			}
			var v protocol.ToolResultPayload
			if json.Unmarshal(m.Payload, &v) == nil {
				select {
				case t.tool <- v:
				default:
				}
			}
		case protocol.TurnCommitted:
			var v protocol.TurnCommittedPayload
			if !t.finished || json.Unmarshal(m.Payload, &v) != nil {
				return true
			}
			k.commit(m, t, v)
		case protocol.TurnCancel:
			if !t.isolated && t.body == nil {
				k.invalidate(m.BotID, m.SessionID)
			}
			t.cancel()
			delete(k.turns, m.TurnID)
		}
	}
	return true
}

func (k *Kernel) commit(m protocol.Message, t *localTurn, v protocol.TurnCommittedPayload) {
	if v.Status != "succeeded" {
		k.invalidate(m.BotID, m.SessionID)
	}
	if a := t.memory; a != nil && len(a.changes) > 0 {
		p := k.stores[m.BotID]
		if p == nil || p.epoch != m.HostEpoch || v.Status != "succeeded" || !v.MemoryWrite || !workerID.MatchString(v.MessageID) {
			a.failed(memoryDenied("memory commit not authorized"))
		} else if net, err := p.commit(t.ctx, m.TurnID, a.changes, nil); err != nil {
			a.failed(err)
		} else if net != nil {
			m.RequestID = v.MessageID
			k.reply(m, protocol.MemoryChanged, *net)
		}
	}
	t.cancel()
	delete(k.turns, m.TurnID)
}

func (k *Kernel) finish(m protocol.Message, end protocol.TurnFinishPayload, toolKind string) error {
	if end.Status == "succeeded" && len(*end.Text) >= protocol.MaxAnswerBytes {
		return errHostFrameTooLarge
	}
	if end.Status == "failed" {
		end.SanitizeFailure()
		if end.Code != "CLI_ACTION_DENIED" {
			toolKind = ""
		}
		k.recordFailure(m.TurnID, end, toolKind)
	}
	return k.reply(m, protocol.TurnFinish, end)
}

// Keep a bounded, account-local journal outside the Pai memory tree. A
// diagnostic write must never prevent the authoritative finish.
func (k *Kernel) recordFailure(turn string, end protocol.TurnFinishPayload, toolKind string) {
	switch toolKind {
	case "command_execution", "file_change", "mcp_tool_call", "collab_tool_call", "web_search", "tool_call",
		"image_generation", "dynamic_tool_call", "local_shell_call", "file_read", "exec", "exec_command", "shell",
		"view_image", "apply_patch", "read_file", "send_message_to_user_async", "request_user_input_async", "request_user_input":
	default:
		toolKind = ""
	}
	const name = "turn-failures.jsonl"
	root, err := os.OpenRoot(k.root)
	if err != nil {
		return
	}
	defer root.Close()
	if st, err := root.Lstat(name); err == nil {
		if !st.Mode().IsRegular() {
			return
		}
		if st.Size() >= 256<<10 && root.Rename(name, name+".1") != nil {
			return
		}
	}
	f, err := root.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && singleLink(f, st) {
		_ = json.NewEncoder(f).Encode(struct {
			At       time.Time `json:"at"`
			Turn     string    `json:"turn_id"`
			ToolKind string    `json:"tool_kind,omitempty"`
			protocol.TurnFinishPayload
		}{time.Now().UTC(), turn, toolKind, end})
	}
}

// Validate Core's optional reference independently of the execution grant.
func validCanvasInput(d protocol.TurnStartPayload) bool {
	var input struct {
		States json.RawMessage `json:"untrusted_canvas_states"`
	}
	if json.Unmarshal(d.Input, &input) != nil || input.States == nil {
		return true
	}
	var states []json.RawMessage
	if d.Origin != "owner_workbench" || json.Unmarshal(input.States, &states) != nil || len(states) < 1 || len(states) > 3 {
		return false
	}
	for _, raw := range states {
		obj := canvas.Object(raw)
		var id string
		var version int
		if len(obj) != 3 || json.Unmarshal(obj["message_id"], &id) != nil || !workerID.MatchString(id) || json.Unmarshal(obj["version"], &version) != nil || version < 1 || version > 50 || canvas.State(obj["state"]) == "" {
			return false
		}
	}
	return true
}

func (k *Kernel) startRuntime(t *localTurn, p *primary, data protocol.TurnStartPayload) {
	m := t.frame
	data.BotID, data.SessionID = m.BotID, m.SessionID
	data.MemoryRules, data.Soul, data.MemoryCount = "", "", 0
	if protocol.IsolatedQuestion(data.Origin) {
		data.MemoryMode, data.AllowedTools = "", []string{}
		for _, raw := range data.History {
			var msg struct{ Content string }
			if json.Unmarshal(raw, &msg) != nil || !p.safe(msg.Content) {
				t.cancel()
				delete(k.turns, m.TurnID)
				k.finish(m, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "RUNTIME_FAILED", Stage: "setup"}, "")
				return
			}
		}
	} else if data.MemoryMode == "read_only" || data.MemoryMode == "read_write" {
		var err error
		// Retain the local privacy guard and edit fence. Conversation prompts pull facts through memory.
		t.memory, _, err = p.beginMemory(m.TurnID, data.MessageID, nil)
		if err != nil {
			memoryOpenFailure(m.BotID, m.TurnID, err)
			t.cancel()
			delete(k.turns, m.TurnID)
			k.finish(m, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: protocol.CodeHostStorageUnavailable, Stage: "setup"}, "")
			return
		}
		if role, e := p.load(soul); e == nil && p.safe(role) {
			data.Soul = role
			t.memory.observe(role)
			// A generated SOUL contains the display summary when no persona was set.
			var profile map[string]json.RawMessage
			var summary string
			if strings.HasPrefix(role, "# ") && json.Unmarshal(data.Profile, &profile) == nil &&
				json.Unmarshal(profile["summary"], &summary) == nil && summary != "" && strings.HasSuffix(role, "\n"+summary+"\n") {
				delete(profile, "summary")
				data.Profile = marshal(profile)
			}
		}
		var in struct {
			Message string
			Canvas  json.RawMessage `json:"untrusted_canvas_states"`
		}
		if json.Unmarshal(data.Input, &in) != nil || in.Canvas != nil || !p.safe(in.Message) {
			data.MemoryMode = "read_only"
		}
	}
	memoryTools(&data)
	if t.memory != nil && slices.Contains(data.AllowedTools, "read_memory_index") {
		data.MemoryCount = len(t.memory.known)
		data.MemoryRules += "若已有长期记忆，memory {} 提供索引。写作改稿包含内部查阅，须核对未重申的格式偏好，明确禁查除外。零匹配不算核对。本轮只覆盖冲突部分。"
	}
	k.wg.Go(func() { k.run(t.ctx, t, data) })
}

type discoveryKey struct{}

// ReportDiscovery covers the local schema lookup that never enters the tool callback.
func ReportDiscovery(ctx context.Context, op string) {
	if report, _ := ctx.Value(discoveryKey{}).(func(string)); report != nil {
		report(op)
	}
}

func rejectedTool(code, message string) protocol.ToolResultPayload {
	return protocol.ToolResultPayload{Code: code, Result: marshal(map[string]string{"reason": code, "message": message})}
}

// Rebuild deliverable fields only from the current owner input. The only
// additional source is an exact device identifier from Core's device list.
func paiFields(raw, input json.RawMessage, devices []string) json.RawMessage {
	var source struct{ Message string }
	var fields map[string]string
	if json.Unmarshal(input, &source) != nil || json.Unmarshal(raw, &fields) != nil || !protocol.ValidPaiProfile(source.Message, fields["name"], fields["summary"], fields["persona"]) {
		return nil
	}
	for key, value := range fields {
		switch key {
		case "host_node_id":
			if slices.Contains(devices, value) {
				continue
			}
		case "name", "summary", "persona", "role_type", "avatar":
		default:
			return nil
		}
		if !strings.Contains(source.Message, value) {
			return nil
		}
	}
	return marshal(fields)
}

func (k *Kernel) run(ctx context.Context, t *localTurn, d protocol.TurnStartPayload) {
	if k.runtime.Web == nil {
		d.AllowedTools = slices.DeleteFunc(d.AllowedTools, IsWebTool)
	}
	m := t.frame
	var seq int64
	var invoked bool
	var saved []protocol.Credential
	var filter *devicesecrets.Matcher
	defer func() {
		protocol.ClearCredentials(saved)
		if filter != nil {
			filter.Clear()
		}
	}()
	var previous string
	var devices []string
	var committed *protocol.TurnCommittedPayload
	var usage protocol.TokenUsage
	unsafe := func(text string, saving bool) bool {
		return !saving && !protocol.SafeEvidence(text) || k.runtime.ContainsSecret != nil && k.runtime.ContainsSecret(text)
	}
	stream := func(text string) {
		// After a secret save even two innocent-looking fragments could
		// combine to reveal the value. Wait for the filtered final answer.
		if protocol.IsolatedQuestion(d.Origin) || len(saved) != 0 || ctx.Err() != nil || text == previous || unsafe(text, false) {
			return
		}
		seq++
		frame := protocol.TurnStreamPayload{Seq: seq, Text: &text}
		if previous != "" && strings.HasPrefix(text, previous) {
			delta := text[len(previous):]
			frame.Text, frame.Delta = nil, &delta
		}
		if err := k.reply(m, protocol.TurnStream, frame); err != nil {
			// Only a full prefix can bridge this sequence gap.
			previous = ""
			return
		}
		previous = text
	}
	activity := func(op, name, status string) {
		if d.Origin != "owner_workbench" || ctx.Err() != nil || len(op) != 64 {
			return
		}
		if _, err := hex.DecodeString(op); err != nil {
			return
		}
		// Discard any transient draft when a tool takes over the live slot.
		if status == "running" && previous != "" {
			stream("")
		}
		seq++
		_ = k.reply(m, protocol.TurnStream, protocol.TurnStreamPayload{Seq: seq, StepID: op, Tool: name, Status: status})
	}
	ctx = context.WithValue(ctx, discoveryKey{}, func(op string) {
		invoked = true
		activity(op, "find_actions", "running")
		activity(op, "find_actions", "succeeded")
	})
	tool := func(v protocol.ToolCallPayload) (out protocol.ToolResultPayload, err error) {
		invoked = true
		if committed != nil || !slices.Contains(d.AllowedTools, v.Tool) || ctx.Err() != nil {
			return out, os.ErrPermission
		}
		activity(v.OperationID, v.Tool, "running")
		started := time.Now()
		sent := false
		defer func() {
			if v.Tool == "create_pai" && !out.OK && err == nil && workerID.MatchString(m.TurnID) && len(v.OperationID) == 64 {
				if _, e := hex.DecodeString(v.OperationID); e == nil {
					log.Printf("turn_id=%s step_id=%s tool=create_pai stage=tool code=%q elapsed_ms=%d sent_to_core=%t", m.TurnID, v.OperationID, out.Code, time.Since(started).Milliseconds(), sent)
				}
			}
			status := "failed"
			if err == nil && out.OK {
				status = "succeeded"
				if v.Tool == "remember_fact" || v.Tool == "forget_fact" {
					var receipt struct{ Status string }
					if json.Unmarshal(out.Result, &receipt) == nil {
						status = receipt.Status
					}
				}
			}
			activity(v.OperationID, v.Tool, status)
		}()
		if protocol.IsMemoryTool(v.Tool) {
			if t.memory == nil || filter != nil {
				return memoryFailure(memoryDenied("memory unavailable during credential handling"), len(v.Args), v.Tool != "read_memory_index"), nil
			}
			return t.memory.tool(v), nil
		}
		profile := v.Tool == "update_self_profile"
		web := IsWebTool(v.Tool)
		{
			// Match decoded keys and values too: JSON escapes must not bypass the boundary.
			var values strings.Builder
			values.Write(v.Args)
			dec := json.NewDecoder(bytes.NewReader(v.Args))
			for {
				token, err := dec.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					return out, os.ErrPermission
				}
				if text, ok := token.(string); ok {
					values.WriteByte('\n')
					values.WriteString(text)
				}
			}
			text := values.String()
			if filter != nil && filter.Redact(text) != text || unsafe(text, v.Tool == "save_secret") {
				if profile {
					return rejectedTool("PROFILE_DENIED", "Remove credentials and private memory from the profile."), nil
				}
				return rejectedTool("CREDENTIAL_DENIED", "Remove credentials from tool arguments."), nil
			}
			if v.Tool == "delete_pai" {
				if d.Origin != "owner_workbench" || filter != nil {
					return out, os.ErrPermission
				}
				var args map[string]string
				if json.Unmarshal(v.Args, &args) != nil || len(args) != 1 || !workerID.MatchString(args["bot_id"]) {
					return rejectedTool("INVALID_ARGUMENT", "Use the bot_id of another Pai."), nil
				}
			} else if v.Tool == "create_pai" {
				v.Args = paiFields(v.Args, d.Input, devices)
				if v.Args == nil || d.Origin != "owner_workbench" || filter != nil {
					return rejectedTool("PROFILE_SOURCE_DENIED", "Provide a name and duties or a role within the current owner request. Use exact excerpts."), nil
				}
			} else if t.memory != nil {
				for _, body := range t.memory.private {
					if strings.Contains(text, body) && !(profile && strings.Contains(d.Soul, body)) {
						if profile {
							return rejectedTool("PROFILE_DENIED", "Remove credentials and private memory from the profile."), nil
						}
						return rejectedTool("PRIVATE_SOURCE_DENIED", "Private material cannot be sent to this target."), nil
					}
				}
			}
		}
		if (v.Tool == "create_pai" || v.Tool == "delete_pai") && usage.Valid() {
			v.Usage = &usage
		}
		if web {
			if v.Tool == "web_search" && k.runtime.Search != nil {
				return k.runtime.Search(ctx, d.TurnEngine, v), nil
			}
			return k.runtime.Web.Call(ctx, v), nil
		}
		if v.Tool == "save_secret" {
			var arg struct{ Value string }
			if json.Unmarshal(v.Args, &arg) != nil || len(saved) >= protocol.MaxSecretRefs {
				return out, os.ErrPermission
			}
			saved = append(saved, protocol.Credential{Name: "hidden", Value: []byte(arg.Value)})
			if filter != nil {
				filter.Clear()
			}
			filter = devicesecrets.NewMatcher(saved)
		}
		if err := k.reply(m, protocol.HostToolCall, v); err == errHostFrameTooLarge {
			return protocol.ToolResultPayload{Code: "TOOL_INPUT_TOO_LARGE"}, nil
		} else if err != nil {
			return out, err
		}
		select {
		case out = <-t.tool:
			sent = true
			if out.Committed != nil {
				if v.Tool != "create_pai" && v.Tool != "delete_pai" || !out.OK || out.Committed.Status != "succeeded" || !workerID.MatchString(out.Committed.MessageID) {
					return protocol.ToolResultPayload{}, os.ErrInvalid
				}
				committed = out.Committed
			}
			if out.OK && v.Tool == "lookup_nodes" {
				var nodes []struct {
					ID string `json:"node_id"`
				}
				if json.Unmarshal(out.Result, &nodes) == nil {
					for _, node := range nodes {
						devices = append(devices, node.ID)
					}
				}
			}
			return out, nil
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
	started := time.Now()
	text, err := k.runtime.Run(ctx, d, "", &usage, stream, tool)
	if filter != nil {
		t.memory = nil
		text = filter.Redact(text)
	}
	if text != "" && unsafe(text, false) {
		text = ""
		err = RuntimeFailure{Code: "CREDENTIAL_DENIED", Stage: "inference"}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.turns[m.TurnID] != t {
		return
	}
	if committed != nil {
		k.commit(m, t, *committed)
		return
	}
	t.finished = true
	end := protocol.TurnFinishPayload{Seq: seq + 1, Status: "failed", Code: "RUNTIME_FAILED"}
	var f RuntimeFailure
	if err == nil && ctx.Err() == nil && strings.TrimSpace(text) != "" {
		end = protocol.TurnFinishPayload{Seq: seq + 1, Status: "succeeded", Text: &text}
	} else {
		t.memory = nil
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
			end.Code = "MODEL_TIMEOUT"
		case errors.As(err, &f):
			end.Code, end.Stage, end.ExitCode, end.Diagnostics = f.Code, f.Stage, f.ExitCode, f.Diagnostics
			if f.Code == "CLI_INPUT_TOO_LARGE" && f.HistoryTokens > 0 && d.Origin == "owner_workbench" && seq == 0 && !invoked && !usage.Valid() {
				end.HistoryTokens = f.HistoryTokens
			}
		case err == nil && ctx.Err() == nil:
			end.Code = "EMPTY_REPLY"
		}
		end.ElapsedMS = time.Since(started).Milliseconds()
	}
	if usage.Valid() {
		end.Usage = &usage
	}
	err = k.finish(m, end, f.ToolKind)
	if err == errHostFrameTooLarge && end.Status == "succeeded" {
		t.memory = nil
		end.Status, end.Code, end.Text = "failed", "CLI_INCOMPLETE", nil
		end.Diagnostics = &protocol.CLIDiagnostics{Reason: "answer_too_large"}
		end.ElapsedMS = time.Since(started).Milliseconds()
		err = k.finish(m, end, "")
	}
	if err != nil {
		t.cancel()
		delete(k.turns, m.TurnID)
	}
}
