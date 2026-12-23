package main

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

const browserTTL = 45 * time.Second

var browserID = regexp.MustCompile(`^browser-[a-f0-9]{32}$`)
var liveSequence atomic.Int64

type browserPresence struct {
	UserID, Generation, ID, Name string
	OSVersion                    string
	Seen, Created                time.Time
}

func nextLiveEventID() string {
	var seq int64
	for {
		old := liveSequence.Load()
		seq = time.Now().UnixNano()
		if seq <= old {
			seq = old + 1
		}
		if liveSequence.CompareAndSwap(old, seq) {
			break
		}
	}
	return strconv.FormatInt(seq, 10)
}

func (a *app) emitLive(user, kind, resource, key string, payload any) {
	if a.liveBus == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = a.liveBus.Publish(ctx, eventbus.Event{ID: nextLiveEventID(), Type: kind, UserID: user, ResourceType: resource, ResourceID: key, OccurredAt: time.Now().UTC(), Payload: raw})
}
func (a *app) runBrowserPresence(ctx context.Context) {
	for ctx.Err() == nil {
		sub, cancel := context.WithCancel(ctx)
		events, err := a.liveBus.Subscribe(sub)
		if err == nil {
			for e := range events {
				if strings.HasPrefix(e.Type, "presence.browser.") {
					a.applyBrowserPresence(e)
				}
			}
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
func (a *app) applyBrowserPresence(e eventbus.Event) {
	if !browserID.MatchString(e.ResourceID) || e.UserID == "" {
		return
	}
	var payload struct {
		Name       string    `json:"name"`
		OSVersion  string    `json:"os_version"`
		Generation string    `json:"generation"`
		Created    time.Time `json:"created_at"`
	}
	if json.Unmarshal(e.Payload, &payload) != nil || payload.Generation == "" || payload.Name == "" || len(payload.Name) > 128 {
		return
	}
	key := nodeKey(e.UserID, e.ResourceID)
	now := time.Now().UTC()
	a.presenceMu.Lock()
	old, ok := a.browserEntries[key]
	if e.Type == "presence.browser.disconnected" {
		matched := ok && old.Generation == payload.Generation
		if matched {
			delete(a.browserEntries, key)
		}
		a.presenceMu.Unlock()
		if matched {
			a.emitLive(e.UserID, "node.deleted", "node", e.ResourceID, map[string]any{"ephemeral": true})
		}
		return
	}
	if ok && old.Generation != payload.Generation && payload.Created.Before(old.Created) {
		a.presenceMu.Unlock()
		return
	}
	created := payload.Created
	if ok && old.Generation == payload.Generation {
		created = old.Created
	}
	if a.browserEntries == nil {
		a.browserEntries = map[string]browserPresence{}
	}
	osVersion := protocol.CleanOSVersion(payload.OSVersion)
	a.browserEntries[key] = browserPresence{UserID: e.UserID, Generation: payload.Generation, ID: e.ResourceID, Name: payload.Name, OSVersion: osVersion, Seen: now, Created: created}
	a.presenceMu.Unlock()
	if !ok || old.Name != payload.Name || old.OSVersion != osVersion {
		a.emitLive(e.UserID, "node.updated", "node", e.ResourceID, map[string]any{"ephemeral": true, "device_type": "browser", "online": true, "os_version": osVersion})
	}
}
func (a *app) appendBrowserPresence(p actor, rows json.RawMessage) json.RawMessage {
	var list []json.RawMessage
	must(json.Unmarshal(rows, &list))
	a.presenceMu.Lock()
	defer a.presenceMu.Unlock()
	now := time.Now()
	browsers := []browserPresence{}
	for _, b := range a.browserEntries {
		browsers = append(browsers, b)
	}
	sort.Slice(browsers, func(i, j int) bool { return browsers[i].ID < browsers[j].ID })
	for _, b := range browsers {
		if b.UserID != p.UserID || now.Sub(b.Seen) >= browserTTL {
			continue
		}
		raw, err := json.Marshal(map[string]any{"user_id": b.UserID, "node_id": b.ID, "name": b.Name, "alias": "", "os_version": b.OSVersion, "device_type": "browser", "kind": "device", "is_cloud_pc": false, "ready_for_bots": false, "has_configured_agent": false, "online": true, "ephemeral": true, "owned": true, "supports_agents": false, "supports_file_transfer": false, "supports_terminal": false, "supports_remote_desktop": false, "mcp_capabilities": []any{}, "agents": []any{}, "engines": []any{}, "last_seen": b.Seen, "created_at": b.Created})
		must(err)
		list = append(list, raw)
	}
	raw, err := json.Marshal(list)
	must(err)
	return raw
}
func (a *app) cleanBrowserPresence(now time.Time) {
	a.presenceMu.Lock()
	expired := []browserPresence{}
	for k, b := range a.browserEntries {
		if now.Sub(b.Seen) >= browserTTL {
			delete(a.browserEntries, k)
			expired = append(expired, b)
		}
	}
	a.presenceMu.Unlock()
	for _, b := range expired {
		a.emitLive(b.UserID, "node.deleted", "node", b.ID, map[string]any{"ephemeral": true})
	}
}
