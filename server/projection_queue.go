package main

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

type nodePreference struct {
	user, bot, node, engine, worker string
	completed                       time.Time
}

type preferenceQueue struct {
	mu      sync.Mutex
	pending map[string]nodePreference
	busy    map[string]bool
	running int
}

// Collapse successive successes even while Resource is unavailable. No reader
// of a device socket waits for a lease or for a worker slot.
func (a *app) queuePreference(p nodePreference) {
	q := &a.preferences
	key := p.user + "/" + p.bot
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pending == nil {
		q.pending = make(map[string]nodePreference)
		q.busy = make(map[string]bool)
	}
	if prev, ok := q.pending[key]; ok {
		if p.completed.Before(prev.completed) || (p.completed.Equal(prev.completed) && p.worker <= prev.worker) {
			return
		}
	} else if len(q.pending) >= 256 {
		log.Print("preference queue full")
		return
	}
	q.pending[key] = p
	if !q.busy[p.user] && q.running < 4 {
		q.running++
		go a.drainPreferences()
	}
}

func (a *app) drainPreferences() {
	q := &a.preferences
	for {
		q.mu.Lock()

		var job nodePreference
		for k, p := range q.pending {
			if q.busy[p.user] {
				continue
			}
			q.busy[p.user] = true
			job = p
			delete(q.pending, k)
			break
		}
		if job.user == "" {
			q.running--
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
		a.projectNodePreference(context.Background(), job)
		q.mu.Lock()
		delete(q.busy, job.user)
		q.mu.Unlock()
	}
}

func (a *app) rememberNode(ctx context.Context, user, bot, node, engine string) {
	a.projectNodePreference(ctx, nodePreference{user: user, bot: bot, node: node, engine: engine})
}

func (a *app) projectNodePreference(parent context.Context, p nodePreference) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("node preference skipped user=%s bot=%s error=%T", p.user, p.bot, v)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 20*time.Second)
	defer cancel()
	ctx, release, err := a.beginMemoryWrite(ctx, p.user)
	if err != nil {
		log.Printf("node preference lease unavailable user=%s bot=%s", p.user, p.bot)
		return
	}
	defer release()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.user)
		if !activeUser(ctx, t, p.user) {
			return
		}
		// An older job may have left the queue first but acquired its lease last.
		if p.worker != "" && !exists(ctx, t, `SELECT 1 FROM (SELECT id FROM workers WHERE user_id=$1 AND bot_id=$2 AND status='succeeded' ORDER BY updated_at DESC,id DESC LIMIT 1) latest WHERE id=$3`, p.user, p.bot, p.worker) {
			return
		}
		if !exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2", p.user, p.node) || !exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", p.user, p.bot) {
			return
		}
		a.writeNodePreference(ctx, t, p.user, p.bot, p.node, p.engine)
		exec(ctx, t, "UPDATE bots SET last_node_id=$3,last_engine=$4 WHERE user_id=$1 AND id=$2 AND (last_node_id IS DISTINCT FROM $3 OR last_engine IS DISTINCT FROM $4)", p.user, p.bot, p.node, p.engine)
	})
}

func (a *app) repairProjectMemory(parent context.Context, user string) (ok bool) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("project memory repair user=%s error=%T", user, v)
		}
	}()
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	ctx, release, err := a.beginMemoryWrite(ctx, user)
	if err != nil {
		log.Printf("project memory lease unavailable user=%s", user)
		return false
	}
	defer release()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		if !activeUser(ctx, t, user) {
			return
		}
		a.syncProjectMemory(ctx, t, user, "")
		a.removeNodePreferences(ctx, t, user, "")
	})
	return true
}

// Page through accounts without retaining a DB connection during repairs.
// Retry only failures, with a bounded number of concurrent leases.
func (a *app) refreshProjectMemories(ctx context.Context) {
	var retry []string
	for first := true; ctx.Err() == nil; first = false {
		jobs := make(chan string, 16)
		var wg sync.WaitGroup
		var mu sync.Mutex
		var failed []string
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for user := range jobs {
					if ctx.Err() != nil {
						return
					}
					if !a.repairProjectMemory(ctx, user) {
						mu.Lock()
						failed = append(failed, user)
						mu.Unlock()
					}
				}
			}()
		}
		send := func(user string) {
			select {
			case jobs <- user:
			case <-ctx.Done():
			}
		}
		if first {
			after := ""
			for ctx.Err() == nil {
				var ids []string
				rows, err := a.db.QueryContext(ctx, "SELECT id FROM users WHERE deleted_at IS NULL AND id>$1 ORDER BY id LIMIT 128", after)
				if err == nil {
					for rows.Next() {
						var user string
						if err = rows.Scan(&user); err != nil {
							break
						}
						ids = append(ids, user)
					}
					if err == nil {
						err = rows.Err()
					}
					rows.Close()
				}
				if err != nil {
					log.Print("project memory account scan failed")
					select {
					case <-ctx.Done():
					case <-time.After(30 * time.Second):
					}
					continue
				}
				for _, user := range ids {
					send(user)
					after = user
				}
				if len(ids) < 128 {
					break
				}
			}
		} else {
			for _, user := range retry {
				send(user)
			}
		}
		close(jobs)
		wg.Wait()
		if len(failed) == 0 {
			return
		}
		retry = failed
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}
