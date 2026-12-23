package host

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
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

// Run receives no socket, account credential, executable name or Worker capability.
type Runtime struct {
	Ready func(protocol.TurnEngine) bool
	Run   func(context.Context, protocol.TurnStartPayload, string, func(string), func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []Change, error)
}
type reservation struct {
	frame protocol.Message
	offer protocol.TurnOfferPayload
}
type localTurn struct {
	ctx      context.Context
	frame    protocol.Message
	cancel   context.CancelFunc
	tool     chan protocol.ToolResultPayload
	changes  []Change
	finished bool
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
	nightly          map[string]protocol.Message
}

func nonce() string { var b [16]byte; _, _ = rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func NewKernel(ctx context.Context, state, service, user, node, generation string, rt Runtime, send func(protocol.Message) error) (*Kernel, error) {
	root := filepath.Join(state, "hosts", checksum(service+"\x00"+user+"\x00"+node))
	if err := os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	k := &Kernel{ctx: ctx, stop: cancel, root: root, generation: generation, runtime: rt, send: send, stores: map[string]*primary{}, prepared: map[string]*primary{}, setups: map[string]context.CancelFunc{}, offers: map[string]reservation{}, turns: map[string]*localTurn{}, nightly: map[string]protocol.Message{}}
	k.wg.Go(func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-tick.C:
				k.night(now)
			}
		}
	})
	return k, nil
}
func (k *Kernel) Close() {
	k.stop()
	k.wg.Wait()
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, p := range k.stores {
		p.close()
	}
	for _, p := range k.prepared {
		p.close()
	}
}
func marshal(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
func (k *Kernel) reply(m protocol.Message, kind string, v any) error {
	frame := protocol.Message{Type: kind, RequestID: m.RequestID, ConnectionID: k.generation, BotID: m.BotID, HostEpoch: m.HostEpoch, SessionID: m.SessionID, TurnID: m.TurnID, Payload: marshal(v)}
	if len(marshal(frame)) > protocol.MaxHostFrameBytes {
		return os.ErrInvalid
	}
	return k.send(frame)
}
func sameTurn(x, y protocol.Message) bool {
	return x.BotID == y.BotID && x.HostEpoch == y.HostEpoch && x.SessionID == y.SessionID && x.TurnID == y.TurnID && x.RequestID == y.RequestID
}
func (k *Kernel) sync(m protocol.Message) {
	var cfg protocol.HostSyncPayload
	if json.Unmarshal(m.Payload, &cfg) != nil || cfg.Bots == nil {
		return
	}
	k.config = cfg
	clear(k.nightly)
	state := protocol.HostStatePayload{RuntimeReady: k.runtime.Run != nil, Bots: []protocol.HostBotState{}}
	next := map[string]*primary{}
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
			p, _ = openPrimary(k.root, b.ID, b.HostEpoch, false)
			if p == nil && workerID.MatchString(b.SetupAttempt) {
				p, _ = openPrimary(k.root, b.ID, b.HostEpoch, true)
			}
		}
		status := "storage_unavailable"
		if p != nil && p.epoch == b.HostEpoch && p.available() {
			next[b.ID] = p
			status = "ready"
		} else if p != nil && k.stores[b.ID] == nil {
			p.close()
		}
		state.Bots = append(state.Bots, protocol.HostBotState{ID: b.ID, HostEpoch: b.HostEpoch, State: status})
	}
	for id, p := range k.stores {
		if next[id] == nil {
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
}
func (k *Kernel) Handle(m protocol.Message) bool {
	switch m.Type {
	case protocol.HostSync, protocol.PaiSetup, protocol.PaiPrepare, protocol.TurnOffer, protocol.TurnStart, protocol.TurnCancel, protocol.HostToolResult, protocol.TurnCommitted, protocol.MemoryRead, protocol.UpkeepResult:
	default:
		return false
	}
	if m.ConnectionID != k.generation || !workerID.MatchString(m.RequestID) || len(marshal(m)) > protocol.MaxHostFrameBytes {
		return true
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.ctx.Err() != nil {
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
			if p, err := openPrimary(k.root, m.BotID, 1, true); err == nil {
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
	case protocol.MemoryRead:
		var r protocol.MemoryReadPayload
		if json.Unmarshal(m.Payload, &r) != nil {
			return true
		}
		v, err := p.read(r.EntryID)
		if err != nil {
			v = protocol.MemoryResultPayload{Code: protocol.CodeHostStorageUnavailable}
		}
		k.reply(m, protocol.MemoryResult, v)
	case protocol.UpkeepResult:
		k.applyNight(m, p)
	case protocol.TurnOffer:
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
			delete(k.nightly, m.BotID)
		}
		answer := protocol.TurnReadyPayload{OK: valid}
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
			k.reply(m, protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "HOST_TIMEOUT"})
			return true
		}
		page, err := p.read("")
		if err != nil {
			k.reply(m, protocol.TurnFinish, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "HOST_STORAGE_UNAVAILABLE"})
			return true
		}
		content := ""
		if data.MemoryMode == "read_only" || data.MemoryMode == "read_write" {
			content = *page.Content
		}
		ctx, cancel := context.WithDeadline(k.ctx, data.ExpiresAt)
		t := &localTurn{ctx: ctx, frame: m, cancel: cancel, tool: make(chan protocol.ToolResultPayload, 1)}
		k.turns[m.TurnID] = t
		context.AfterFunc(ctx, func() {
			k.mu.Lock()
			defer k.mu.Unlock()
			if k.turns[m.TurnID] == t {
				delete(k.turns, m.TurnID)
			}
		})
		k.wg.Go(func() { k.run(ctx, t, data, content) })
	default:
		t := k.turns[m.TurnID]
		if t == nil || !sameTurn(m, t.frame) {
			return true
		}
		switch m.Type {
		case protocol.HostToolResult:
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
			if v.Status == "succeeded" && v.MemoryWrite && workerID.MatchString(v.MessageID) && len(t.changes) > 0 {
				if changed, _ := p.commit(t.ctx, m.TurnID, t.changes, nil); changed {
					k.changed(m)
				}
			}
			t.cancel()
			delete(k.turns, m.TurnID)
		case protocol.TurnCancel:
			t.cancel()
			delete(k.turns, m.TurnID)
		}
	}
	return true
}
func (k *Kernel) changed(m protocol.Message) {
	m.RequestID = nonce()
	m.SessionID = ""
	m.TurnID = ""
	k.reply(m, protocol.MemoryChanged, struct{}{})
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

func (k *Kernel) run(ctx context.Context, t *localTurn, d protocol.TurnStartPayload, page string) {
	m := t.frame
	var seq int64
	var saved []protocol.Credential
	var filter *devicesecrets.Matcher
	defer func() {
		protocol.ClearCredentials(saved)
		if filter != nil {
			filter.Clear()
		}
	}()
	stream := func(s string) {
		// Partial output can split a pasted value. Only publish the filtered final answer.
		if len(saved) == 0 && ctx.Err() == nil {
			seq++
			k.reply(m, protocol.TurnStream, protocol.TurnStreamPayload{Seq: seq, Text: &s})
		}
	}
	tool := func(v protocol.ToolCallPayload) (protocol.ToolResultPayload, error) {
		var out protocol.ToolResultPayload
		if !slices.Contains(d.AllowedTools, v.Tool) || strings.Contains(v.Tool, "memory") || ctx.Err() != nil {
			return out, os.ErrPermission
		}
		if page != "" || filter != nil {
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
			if filter != nil && filter.Redact(values.String()) != values.String() {
				return out, os.ErrPermission
			}
			for line := range strings.Lines(page) {
				if body, ok := strings.CutPrefix(strings.TrimSpace(line), "- "); ok && body != "" && strings.Contains(values.String(), body) {
					return out, os.ErrPermission
				}
			}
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
		if err := k.reply(m, protocol.HostToolCall, v); err == os.ErrInvalid {
			return protocol.ToolResultPayload{Code: "TOOL_INPUT_TOO_LARGE"}, nil
		} else if err != nil {
			return out, err
		}
		select {
		case out = <-t.tool:
			return out, nil
		case <-ctx.Done():
			return out, ctx.Err()
		}
	}
	text, changes, err := k.runtime.Run(ctx, d, page, stream, tool)
	if filter != nil {
		changes = nil
		text = filter.Redact(text)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.turns[m.TurnID] != t {
		return
	}
	t.finished = true
	end := protocol.TurnFinishPayload{Seq: seq + 1, Status: "failed", Code: "RUNTIME_FAILED"}
	if err == nil && ctx.Err() == nil && strings.TrimSpace(text) != "" && len(text) < 128<<10 {
		end = protocol.TurnFinishPayload{Seq: seq + 1, Status: "succeeded", Text: &text}
		if d.MemoryMode == "read_write" && slices.Contains(d.AllowedTools, "save_memory") {
			var in struct{ Message string }
			_ = json.Unmarshal(d.Input, &in)
			for _, c := range changes {
				if c.Body != "" && safeEvidence(in.Message) && safeEvidence(c.Body) && strings.Contains(in.Message, c.Body) {
					c.Evidence = d.MessageID
					t.changes = append(t.changes, c)
				}
			}
		}
	}
	if k.reply(m, protocol.TurnFinish, end) != nil {
		t.cancel()
		delete(k.turns, m.TurnID)
	}
}
func safeEvidence(v string) bool {
	if len(v) > 2048 || strings.ContainsAny(v, "\r\n\x00") {
		return false
	}
	for _, s := range []string{"password", "token", "api_key", "secret", "bearer ", "sk-", "密钥", "密码", "private key", "~/.ssh/", "/user-cli-homes/", "/secrets/", "[redacted]"} {
		if strings.Contains(strings.ToLower(v), s) {
			return false
		}
	}
	return true
}
func (k *Kernel) idle(bot string) bool {
	for _, t := range k.turns {
		if t.frame.BotID == bot {
			return false
		}
	}
	return true
}
func (k *Kernel) night(now time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	loc, e := time.LoadLocation(k.config.Timezone)
	if e != nil || !k.config.UpkeepEnabled || now.In(loc).Hour() != k.config.NightlyHour || k.ctx.Err() != nil {
		return
	}
	day := now.In(loc).Format(time.DateOnly)
	for bot, p := range k.stores {
		if !k.idle(bot) || k.nightly[bot].RequestID != "" || !p.available() {
			continue
		}
		var prev, raw string
		if p.db.QueryRow("SELECT night,cursor FROM identity").Scan(&prev, &raw) != nil || day == prev {
			continue
		}
		var req protocol.UpkeepContextPayload
		if json.Unmarshal([]byte(raw), &req) != nil {
			continue
		}
		req.Limit = 32
		m := protocol.Message{BotID: bot, HostEpoch: p.epoch, RequestID: nonce()}
		m.Payload = marshal(day)
		if k.reply(m, protocol.UpkeepContext, req) == nil {
			k.nightly[bot] = m
		}
	}
}
func (k *Kernel) applyNight(m protocol.Message, p *primary) {
	pending := k.nightly[m.BotID]
	if pending.RequestID != m.RequestID {
		return
	}
	delete(k.nightly, m.BotID)
	var out protocol.UpkeepResultPayload
	var day string
	if json.Unmarshal(m.Payload, &out) != nil || !out.Enabled || out.Timezone != k.config.Timezone || !k.config.UpkeepEnabled || !k.idle(m.BotID) || json.Unmarshal(pending.Payload, &day) != nil {
		return
	}
	var changes []Change
	for _, raw := range out.Messages {
		var v struct{ ID, Content string }
		if json.Unmarshal(raw, &v) != nil || !workerID.MatchString(v.ID) {
			return
		}
		for _, prefix := range []string{"记住：", "Remember: "} {
			if note, ok := strings.CutPrefix(v.Content, prefix); ok && safeEvidence(note) && strings.TrimSpace(note) != "" {
				changes = append(changes, Change{Body: note, Evidence: v.ID})
			}
		}
	}
	if changed, err := p.commit(k.ctx, m.RequestID, changes, &checkpoint{day, out.Next}); changed && !errors.Is(err, context.Canceled) {
		k.changed(m)
	}
}
