// Package connector runs IM connections. The host owns configuration, durable
// acceptance and delivery authorization. Drivers only translate provider frames.
package connector

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

type Config struct {
	UserID, ID, BotID, Kind, AppID, Secret string
	AllowedSenders                         []string
}

// ReplyID correlates a reply on the wire. MessageID identifies an incoming
// message across redeliveries; WeCom uses different values for these two IDs.
type Inbound struct {
	UserID, ConnectorID, BotID, Kind, AppID                            string
	ChatID, ChatType, MessageID, ReplyID, SenderID, SenderOpenID, Text string
	SentAt                                                             time.Time
}

type Delivery struct{ ChatID, ReplyID, Text, DeliveryID, AppID string }

type Host interface {
	LoadIMConfigs(context.Context) ([]Config, error)
	ReportIMState(context.Context, Config, string)
	SubmitIM(context.Context, Inbound) error
}

type driver interface {
	run(context.Context, func(string), func(context.Context, Inbound) error) error
	send(context.Context, Delivery) error
	test(context.Context) error
}

type key struct{ user, id string }
type connection struct {
	config Config
	driver driver
	state  string
	retry  bool
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
}

type probe struct {
	config Config
	cancel context.CancelFunc
}

type Manager struct {
	host               Host
	wake               chan struct{}
	mu                 sync.RWMutex
	connections        map[key]*connection
	probes             map[key]probe
	running            context.Context
	changed            chan struct{}
	feishuAPI, wecomWS string
	heartbeat, retry   time.Duration
}

// Endpoints are process configuration, never fields on a user-managed connector.
type Option func(*Manager)

func WithWeComEndpoint(url string) Option  { return func(m *Manager) { m.wecomWS = url } }
func WithFeishuEndpoint(url string) Option { return func(m *Manager) { m.feishuAPI = url } }

func NewManager(host Host, options ...Option) *Manager {
	m := &Manager{host: host, wake: make(chan struct{}, 1), changed: make(chan struct{}), connections: make(map[key]*connection), probes: make(map[key]probe),
		feishuAPI: "https://open.feishu.cn", wecomWS: "wss://openws.work.weixin.qq.com",
		heartbeat: 30 * time.Second, retry: time.Second}
	for _, option := range options {
		option(m)
	}
	return m
}

func (m *Manager) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) Run(ctx context.Context) {
	m.mu.Lock()
	if m.running != nil {
		m.mu.Unlock()
		return
	}
	m.running = ctx
	m.notifyLocked()
	m.mu.Unlock()
	defer func() {
		m.reconcile(ctx, nil)
		m.mu.Lock()
		m.running = nil
		m.notifyLocked()
		m.mu.Unlock()
	}()
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if configs, err := m.host.LoadIMConfigs(ctx); err == nil {
			m.reconcile(ctx, configs)
		}
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
		case <-ticker.C:
		}
	}
}

// A waiter observes the state and this channel under the same lock, so it
// cannot miss a fast authentication failure or a configuration replacement.
func (m *Manager) notifyLocked() {
	close(m.changed)
	m.changed = make(chan struct{})
}

func same(a, b Config) bool {
	return a.UserID == b.UserID && a.ID == b.ID && a.BotID == b.BotID &&
		a.Kind == b.Kind && a.AppID == b.AppID && a.Secret == b.Secret &&
		slices.Equal(a.AllowedSenders, b.AllowedSenders)
}

// Run serializes configuration snapshots. A retiring connection finishes its
// callbacks before a replacement can authenticate or publish its status.
func (m *Manager) reconcile(ctx context.Context, configs []Config) {
	want := make(map[key]Config, len(configs))
	for _, c := range configs {
		want[key{c.UserID, c.ID}] = c
	}
	var retiring []*connection
	m.mu.Lock()
	for k, conn := range m.connections {
		if c, ok := want[k]; ok && same(c, conn.config) && !conn.retry {
			delete(want, k)
			continue
		}
		delete(m.connections, k)
		conn.cancel()
		m.notifyLocked()
		retiring = append(retiring, conn)
	}
	m.mu.Unlock()
	for _, old := range retiring {
		<-old.done
		if _, replaced := want[key{old.config.UserID, old.config.ID}]; !replaced && ctx.Err() == nil {
			m.host.ReportIMState(ctx, old.config, "disabled")
		}
	}
	for k, c := range want {
		if ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		if p, ok := m.overlappingProbeLocked(c); ok {
			// A newly enabled receiver owns this account. Its socket can open
			// once the temporary authentication handshake has torn down.
			p.cancel()
			m.mu.Unlock()
			continue
		}
		runCtx, cancel := context.WithCancel(ctx)
		conn := &connection{config: c, ctx: runCtx, cancel: cancel, driver: m.newDriver(c), done: make(chan struct{})}
		m.connections[k] = conn
		m.notifyLocked()
		m.mu.Unlock()
		go m.run(conn)
	}
}

func (m *Manager) newDriver(c Config) driver {
	switch c.Kind {
	case "feishu":
		return newFeishu(c, m.feishuAPI)
	case "wechat":
		return &wecom{config: c, endpoint: m.wecomWS, heartbeat: m.heartbeat}
	}
	return nil
}

func (m *Manager) run(conn *connection) {
	defer close(conn.done)
	c := conn.config
	set := func(state string) {
		m.mu.Lock()
		if conn.ctx.Err() != nil || conn.state == state {
			m.mu.Unlock()
			return
		}
		conn.state = state
		m.notifyLocked()
		m.mu.Unlock()
		m.host.ReportIMState(conn.ctx, c, state)
	}
	set("connecting")
	if conn.driver == nil || c.Secret == "" || c.AppID == "" {
		set("error")
		return
	}
	accept := func(ctx context.Context, in Inbound) error {
		if conn.ctx.Err() != nil {
			return conn.ctx.Err()
		}
		if in.ChatID == "" || in.MessageID == "" || in.ReplyID == "" || strings.TrimSpace(in.Text) == "" || (in.SenderID == "" && in.SenderOpenID == "") {
			return nil
		}
		if in.ChatType != "p2p" && in.ChatType != "group" {
			return nil
		}
		if len(c.AllowedSenders) > 0 && !(in.SenderID != "" && slices.Contains(c.AllowedSenders, in.SenderID)) && !(in.SenderOpenID != "" && slices.Contains(c.AllowedSenders, in.SenderOpenID)) {
			return nil
		}
		in.UserID, in.ConnectorID, in.BotID, in.Kind, in.AppID = c.UserID, c.ID, c.BotID, c.Kind, c.AppID
		err := m.host.SubmitIM(ctx, in)
		if errors.Is(err, ErrInvalidEvent) {
			return nil
		}
		return err
	}
	delay := m.retry
	for conn.ctx.Err() == nil {
		err := conn.driver.run(conn.ctx, func(s string) {
			if s == "connected" {
				delay = m.retry
			}
			set(s)
		}, accept)
		if conn.ctx.Err() != nil {
			return
		}
		if errors.Is(err, errCredentials) {
			set("error")
			return
		}
		if errors.Is(err, errSuperseded) {
			set("disconnected")
			return
		}
		set("disconnected")
		set("reconnecting")
		select {
		case <-conn.ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 30*time.Second)
	}
}

// ErrInvalidEvent marks a permanently invalid inbound event. Only transient
// acceptance errors should trigger provider or local retries.
var ErrInvalidEvent = errors.New("invalid IM event")

var (
	errDisconnected = errors.New("connector disconnected")
	errCredentials  = errors.New("connector credentials rejected")
	errSuperseded   = errors.New("another connection took over")
	errDelivery     = errors.New("connector delivery failed")
)

func (m *Manager) State(userID, id string) string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	conn := m.connections[key{userID, id}]
	if conn == nil {
		return "disconnected"
	}
	if conn.state == "" {
		return "connecting"
	}
	return conn.state
}

func (m *Manager) Send(ctx context.Context, userID, id string, d Delivery) error {
	if d.ChatID == "" || strings.TrimSpace(d.Text) == "" {
		return errDelivery
	}
	m.mu.RLock()
	conn := m.connections[key{userID, id}]
	ready := conn != nil && conn.state == "connected" && (d.AppID == "" || d.AppID == conn.config.AppID)
	m.mu.RUnlock()
	if !ready || conn.ctx.Err() != nil {
		return errDisconnected
	}
	sendCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	stop := context.AfterFunc(conn.ctx, cancel)
	defer stop()
	defer cancel()
	return conn.driver.send(sendCtx, d)
}

func (m *Manager) Test(ctx context.Context, c Config) error {
	if c.AppID == "" || c.Secret == "" {
		return errCredentials
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	d := m.newDriver(c)
	if d == nil {
		return errCredentials
	}
	if c.Kind == "feishu" {
		return d.test(ctx)
	}

	// WeCom allows one subscribed socket per provider account, including
	// across tenants. A disabled duplicate or stale PATCH snapshot must
	// never displace that account's authorized receiver.
	configs, err := m.host.LoadIMConfigs(ctx)
	if err != nil {
		return errDisconnected
	}
	enabled := false
	for _, current := range configs {
		if !overlaps(current, c) {
			continue
		}
		if !same(current, c) {
			return errAccountInUse
		}
		enabled = true
	}

	m.mu.Lock()
	running := m.running
	for _, conn := range m.connections {
		if overlaps(conn.config, c) && (!same(conn.config, c) || !enabled) {
			m.mu.Unlock()
			return errAccountInUse
		}
	}
	if enabled && running != nil {
		m.mu.Unlock()
		return m.testManaged(ctx, running, c)
	}
	if _, ok := m.overlappingProbeLocked(c); ok {
		m.mu.Unlock()
		return errAccountInUse
	}
	k := key{c.UserID, c.ID}
	m.probes[k] = probe{config: c, cancel: cancel}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.probes, k)
		m.mu.Unlock()
		m.Wake()
	}()
	return d.test(ctx)
}

var errAccountInUse = errors.New("connector configuration changed or provider account already in use")

func overlaps(a, b Config) bool {
	return (a.UserID == b.UserID && a.ID == b.ID) || (a.Kind == "wechat" && b.Kind == "wechat" && a.AppID == b.AppID)
}

func (m *Manager) overlappingProbeLocked(c Config) (probe, bool) {
	for _, p := range m.probes {
		if overlaps(p.config, c) {
			return p, true
		}
	}
	return probe{}, false
}

func (m *Manager) testManaged(ctx, running context.Context, c Config) error {
	k := key{c.UserID, c.ID}
	m.mu.Lock()
	var previous *connection
	if conn := m.connections[k]; conn != nil && same(conn.config, c) &&
		(conn.state == "error" || conn.state == "disconnected") {
		previous = conn
		conn.retry = true
	}
	m.mu.Unlock()
	m.Wake()
	for {
		m.mu.RLock()
		conn := m.connections[k]
		change := m.changed
		if conn != nil && conn != previous && same(c, conn.config) {
			state := conn.state
			d := conn.driver.(*wecom)
			m.mu.RUnlock()
			switch state {
			case "connected":
				return d.ping(ctx)
			case "error":
				return errCredentials
			}
		} else {
			m.mu.RUnlock()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-running.Done():
			return errDisconnected
		case <-change:
		}
	}
}
