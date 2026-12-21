package main

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const codexAccount = "oauth_openai-codex"

// The revision includes user, account, binding and credential version. A late
// request can only write its original slot, never a replacement login's.
type accountQuota struct {
	mu        sync.Mutex
	value     *protocol.AgentQuota
	nextProbe time.Time
	expires   *time.Timer
}

func (a *app) quotaSlot(revision string) *accountQuota {
	v, _ := a.accountQuotas.LoadOrStore(revision, &accountQuota{})
	q := v.(*accountQuota)
	q.mu.Lock()
	if q.expires == nil {
		q.expires = time.AfterFunc(15*time.Minute, func() { a.accountQuotas.CompareAndDelete(revision, q) })
	}
	q.mu.Unlock()
	return q
}

var quotaName = regexp.MustCompile(`^[1-9][0-9]{0,5}(分钟|小时|天)窗口$`)

func (a *app) saveAccountQuota(user, revision string, q *accountQuota, raw *protocol.AgentQuota, google bool) {
	now := time.Now().UTC()
	value := a.cleanCloudQuota(raw, now)
	if value == nil || len(value.Windows) == 0 || value.UpdatedAt == nil || value.UpdatedAt.Before(now.Add(-15*time.Minute)) || value.UpdatedAt.After(now.Add(time.Minute)) {
		return
	}
	value.Label, value.Summary, value.Scope = "", "", "user"
	for _, w := range value.Windows {
		if !quotaName.MatchString(w.Name) || !google && w.Group != "" {
			return
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if active, _ := a.accountQuotas.Load(revision); active != q || q.value != nil && !value.UpdatedAt.After(*q.value.UpdatedAt) {
		return
	}
	changed := q.value == nil || !reflect.DeepEqual(q.value.Windows, value.Windows)
	q.value = value
	q.expires.Reset(15 * time.Minute)
	if changed && a.db != nil {
		// Coalesce updates for this user. Telemetry errors cannot fail a turn.
		if _, pending := a.quotaNotices.LoadOrStore(user, true); !pending {
			time.AfterFunc(2*time.Second, func() {
				a.quotaNotices.Delete(user)
				ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				_, _ = a.db.ExecContext(ctx, notifyCLISQL, user)
			})
		}
	}
}

func (a *app) captureCodexQuota(l *modelLease, body []byte) {
	var reply struct {
		Quota *protocol.AgentQuota `json:"account_quota"`
	}
	if l.Account != codexAccount || l.quotaVersion == nil || json.Unmarshal(body, &reply) != nil || reply.Quota == nil {
		return
	}
	revision := cloudRevision(l.User, l.Account, l.Binding, l.quotaVersion.Load())
	if slot, ok := a.accountQuotas.Load(revision); ok {
		a.saveAccountQuota(l.User, revision, slot.(*accountQuota), reply.Quota, false)
	}
}

func (a *app) projectAccountQuota(user, binding string, account *modelAccount) {
	if account.ID != codexAccount && account.ID != googleID {
		return
	}
	revision := account.Revision
	if account.Status != "ready" {
		a.accountQuotas.Delete(revision)
		return
	}
	q := a.quotaSlot(revision)
	q.mu.Lock()
	defer q.mu.Unlock()
	now := time.Now()
	account.Quota = cleanQuota(q.value, "user", now)
	if account.ID != googleID || binding == "" || now.Before(q.nextProbe) {
		return
	}
	// Never wait for a network-backed CLI on the account list path.
	q.nextProbe = now.Add(5 * time.Minute)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		var result protocol.AgentQuota
		if a.cliCall(ctx, user, "POST", "/usage", map[string]string{"binding": binding}, &result) == 200 && result.Scope == "user" {
			a.saveAccountQuota(user, revision, q, &result, true)
		}
	}()
}
