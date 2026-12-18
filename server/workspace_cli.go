package main

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"sync"
	"time"
)

const workspaceCLITTL = time.Minute

// Only a confirmed Google logout for the same generation can veto admission. Entry
// identity is the generation: an invalidated flight cannot publish into a
// replacement, even after switching away and back to identical preferences.
type workspaceCLICache struct {
	mu        sync.Mutex
	users     map[string]*workspaceCLIEntry
	nextSweep time.Time
}

type workspaceCLIEntry struct {
	setup                        cloudSetup
	updated, retryAfter, lastUse time.Time
	inFlight, googleLost         bool
}

func (a *app) setCloudPolicy(policy *cloudModelPolicy) {
	c := &a.workspaceCLI
	c.mu.Lock()
	defer c.mu.Unlock()
	a.cloudPolicy.Store(policy)
	c.users = nil
}

func (c *workspaceCLICache) invalidate(user string) {
	c.mu.Lock()
	delete(c.users, user)
	c.mu.Unlock()
}

// Caller holds mu. Evict idle accounts without a timer per user.
func (c *workspaceCLICache) replace(user string, setup cloudSetup, now time.Time) *workspaceCLIEntry {
	if c.users == nil {
		c.users = make(map[string]*workspaceCLIEntry)
	}
	if now.After(c.nextSweep) {
		for id, e := range c.users {
			if !e.inFlight && now.Sub(e.lastUse) > 10*workspaceCLITTL {
				delete(c.users, id)
			}
		}
		c.nextSweep = now.Add(5 * workspaceCLITTL)
	}
	e := &workspaceCLIEntry{setup: setup, lastUse: now}
	c.users[user] = e
	return e
}

func (a *app) workspaceCloudSetup(ctx context.Context, t *sql.Tx, user string) cloudSetup {
	if !a.userManaged() {
		return a.platformView()
	}
	p := readCLI(ctx, t, user)
	required := !p.configured()
	if !required {
		_, err := a.personalChat(ctx, t, user, p, *p.Chat)
		required = err != nil
	}
	c := &a.workspaceCLI
	c.mu.Lock()
	defer c.mu.Unlock()
	if !a.userManaged() {
		return a.platformView()
	}
	now := time.Now()
	e := c.users[user]
	if e == nil || !reflect.DeepEqual(e.setup.cliPreferences, p) {
		e = c.replace(user, cloudSetup{cliPreferences: p, UserManaged: true, Mode: "user_cli"}, now)
	}
	e.lastUse = now
	e.setup.Required = required
	if now.Sub(e.updated) >= workspaceCLITTL && !e.inFlight && !now.Before(e.retryAfter) {
		onTransactionCommit(t, func() { a.refreshWorkspaceCLI(user, e) })
	}
	return e.setup
}

func (a *app) refreshWorkspaceCLI(user string, e *workspaceCLIEntry) {
	c := &a.workspaceCLI
	c.mu.Lock()
	if c.users[user] != e || e.inFlight || time.Since(e.updated) < workspaceCLITTL || time.Now().Before(e.retryAfter) {
		c.mu.Unlock()
		return
	}
	e.inFlight = true
	c.mu.Unlock()
	go func() {
		// The request can finish immediately. cliHTTP bounds the detached call.
		catalog, ok := a.cliProbe(context.Background(), user, nil)
		var count int
		if ok {
			ok = a.db.QueryRow("SELECT count(*) FROM cloud_model_accounts WHERE user_id=$1 AND enabled", user).Scan(&count) == nil
		}
		c.mu.Lock()
		e.inFlight = false
		if c.users[user] != e {
			c.mu.Unlock()
			return
		}
		p := e.setup.cliPreferences
		if !ok || p.Chat != nil && slices.Contains(catalog.incomplete, p.Chat.Engine) ||
			p.Exec != nil && slices.Contains(catalog.incomplete, p.Exec.Engine) {
			e.retryAfter = time.Now().Add(10 * time.Second)
			c.mu.Unlock()
			return
		}
		next := e.setup
		if len(catalog.incomplete) == 0 {
			e.googleLost = !catalog.googleReady(p)
			if !e.googleLost {
				count++
			}
			if p.Chat != nil && p.Chat.Engine == googleID {
				next.Required = !p.configured() || e.googleLost
			}
		}
		next.Count = count
		changed := next != e.setup // same immutable preference pointers
		e.setup, e.updated = next, time.Now()
		c.mu.Unlock()
		if changed {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			// Publish after installing the summary so the resulting delta is hot.
			if _, err := a.db.ExecContext(ctx, notifyCLISQL, user); err != nil {
				// Let a future read retry publication instead of suppressing it
				// as unchanged. Never discard a newer generation.
				c.mu.Lock()
				if c.users[user] == e {
					delete(c.users, user)
				}
				c.mu.Unlock()
			}
		}
	}()
}
