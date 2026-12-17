package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"
)

const domainEventSource = "urn:skiff:core"

// DomainEvent is a committed business fact, not a command or a UI/SSE
// invalidation. The stable message ID survives transport retries.
type DomainEvent struct {
	MessageID  string          `json:"message_id"`
	Source     string          `json:"source"`
	Type       string          `json:"type"`
	Subject    string          `json:"subject"`
	OccurredAt time.Time       `json:"occurred_at"`
	UserID     string          `json:"user_id"`
	Data       json.RawMessage `json:"data"`
}

var workerEventTypes = []string{"worker.dispatched", "worker.waiting_user", "worker.succeeded", "worker.failed", "worker.canceled"}

// A terminal fact awaiting routing owns its original place in the
// session's turn order, even if the router is temporarily unavailable.
const pendingWorkerReceipt = `SELECT 1 FROM worker_completion_listeners l WHERE l.user_id=s.user_id AND l.session_id=s.id AND l.terminal_at IS NOT NULL`

func (e DomainEvent) valid() bool {
	if e.MessageID == "" || e.UserID == "" || e.OccurredAt.IsZero() || e.Source != domainEventSource || e.Subject != "skiff.events."+e.Type {
		return false
	}
	var scope struct {
		NodeID     string `json:"node_id"`
		DeviceType string `json:"device_type"`
		WorkerID   string `json:"worker_id"`
		Status     string `json:"status"`
	}
	if json.Unmarshal(e.Data, &scope) != nil || scope.NodeID == "" {
		return false
	}
	return (slices.Contains(deviceEventTypes, e.Type) && slices.Contains(eventDeviceTypes, scope.DeviceType)) ||
		(slices.Contains(workerEventTypes, e.Type) && scope.WorkerID != "" && (e.Type == "worker.dispatched" || e.Type == "worker."+scope.Status))
}

// Device writes and the Worker state trigger share one transactional outbox.
type DomainEventPublisher interface {
	Publish(context.Context, *sql.Tx, DomainEvent) error
}

type postgresDomainEventPublisher struct{}

func (postgresDomainEventPublisher) Publish(ctx context.Context, t *sql.Tx, e DomainEvent) error {
	if !e.valid() {
		return fmt.Errorf("invalid domain event")
	}
	// Worker state changes also use this database function, including
	// transitions initiated by SQL reconciliation and startup recovery.
	_, err := t.ExecContext(ctx, `SELECT skiff_publish_domain_event($1,$2,$3,$4,$5::jsonb)`, e.MessageID, e.Type, e.UserID, e.OccurredAt, string(e.Data))
	return err
}

var domainEventPublisher DomainEventPublisher = postgresDomainEventPublisher{}

// Snapshot after registration/probes/agent readiness updates, in the same
// transaction as the device state transition. Facts exist without subscribers.
func enqueueDeviceEvent(ctx context.Context, t *sql.Tx, user, node, kind string) {
	var data json.RawMessage
	var occurred time.Time
	must(t.QueryRowContext(ctx, `SELECT jsonb_build_object('node_id',n.id,'device_type',n.device_type,
		'name',COALESCE(NULLIF(n.alias,''),n.name),'os_version',n.os_version,'discovered',n.detected_engines,
		'enabled',COALESCE((SELECT jsonb_agg(a.engine ORDER BY a.engine) FROM node_agents a WHERE a.user_id=n.user_id AND a.node_id=n.id AND a.enabled),'[]'::jsonb)),clock_timestamp()
		FROM agent_nodes n WHERE n.user_id=$1 AND n.id=$2`, user, node).Scan(&data, &occurred))
	must(domainEventPublisher.Publish(ctx, t, DomainEvent{id(), domainEventSource, kind, "skiff.events." + kind, occurred, user, data}))
}

// DomainEventRouter handles only committed facts. Transport delivery, ACK and
// outbox removal are outside Route; the Inbox and queued work are atomic.
type DomainEventRouter struct {
	app      *app
	cooldown time.Duration
}

func (r DomainEventRouter) Route(ctx context.Context, t *sql.Tx, e DomainEvent, now time.Time) bool {
	require(e.valid(), 400, "invalid domain event")
	userLock(ctx, t, e.UserID)
	res, err := t.ExecContext(ctx, `INSERT INTO domain_event_inbox(consumer,message_id,subject) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, eventDurable, e.MessageID, e.Subject)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n == 0 || !activeUser(ctx, t, e.UserID) {
		return false
	}
	if slices.Contains(deviceEventTypes, e.Type) {
		r.routeDevice(ctx, t, e, now)
	} else if isWorkerTerminalEvent(e.Type) {
		r.routeWorkerCompletion(ctx, t, e)
	}
	return true
}

func isWorkerTerminalEvent(kind string) bool {
	return kind == "worker.succeeded" || kind == "worker.failed" || kind == "worker.canceled"
}

func (r DomainEventRouter) routeWorkerCompletion(ctx context.Context, t *sql.Tx, e DomainEvent) {
	var data struct {
		WorkerID string `json:"worker_id"`
	}
	must(json.Unmarshal(e.Data, &data))
	// The single-use listener is allocated at dispatch, not by the model.
	// Match its exact terminal fact and current account/session scope.
	// Preserve the existing cancellation and webhook ownership fences.
	exec(ctx, t, `INSERT INTO bot_collaboration_turns(id,user_id,worker_id,session_id,kind,body,created_at)
		SELECT md5(w.user_id||':'||w.id||':worker-wake'),w.user_id,w.id,s.id,'worker_receipt',left(w.log_summary,1600),$5
		FROM worker_completion_listeners l JOIN workers w ON (w.user_id,w.id)=(l.user_id,l.worker_id)
		JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(l.user_id,l.bot_id,l.session_id)
		WHERE l.user_id=$1 AND l.worker_id=$2 AND l.terminal_message_id=$3
		AND w.status=$4 AND w.session_id=s.id AND s.deleting_at IS NULL
		AND NOT EXISTS(SELECT 1 FROM bot_collaborations c WHERE c.user_id=w.user_id AND c.target_session_id=s.id AND c.id=coalesce(w.collaboration_id,s.collaboration_id) AND c.status='canceled')
		AND NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=s.id AND webhook_origin)
		AND NOT EXISTS(SELECT 1 FROM bot_webhook_deliveries WHERE user_id=w.user_id AND session_id=s.id)
		AND NOT EXISTS(SELECT 1 FROM bot_webhook_event_sessions WHERE session_id=s.id)
		ON CONFLICT DO NOTHING`, e.UserID, data.WorkerID, e.MessageID, strings.TrimPrefix(e.Type, "worker."), e.OccurredAt)
	exec(ctx, t, `DELETE FROM worker_completion_listeners WHERE user_id=$1 AND worker_id=$2 AND terminal_message_id=$3`, e.UserID, data.WorkerID, e.MessageID)
}

func (r DomainEventRouter) routeDevice(ctx context.Context, t *sql.Tx, e DomainEvent, now time.Time) {
	var device struct {
		NodeID     string `json:"node_id"`
		DeviceType string `json:"device_type"`
	}
	must(json.Unmarshal(e.Data, &device))
	var subs []eventSubscription
	must(json.Unmarshal(many(ctx, t, `SELECT s.* FROM bot_event_subscriptions s JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
		WHERE s.user_id=$1 AND s.event_type=$2 AND s.enabled AND s.created_at<=$3 AND b.deleted_at IS NULL AND b.deleting_at IS NULL ORDER BY s.id`, e.UserID, e.Type, e.OccurredAt), &subs))
	byBot := map[string][]string{}
	for _, s := range subs {
		if !s.Filters.matches(device.DeviceType, device.NodeID) {
			continue
		}
		if e.Type != "device.joined" {
			res, err := t.ExecContext(ctx, `INSERT INTO bot_event_subscription_cooldowns(subscription_id,node_id,last_triggered_at) VALUES($1,$2,$3)
				ON CONFLICT(subscription_id,node_id) DO UPDATE SET last_triggered_at=excluded.last_triggered_at
				WHERE bot_event_subscription_cooldowns.last_triggered_at<=$4`, s.ID, device.NodeID, now, now.Add(-r.cooldown))
			must(err)
			n, err := res.RowsAffected()
			must(err)
			if n == 0 {
				continue
			}
		}
		if _, ok := byBot[s.BotID]; !ok {
			byBot[s.BotID] = nil
		}
		if s.Instruction != "" {
			byBot[s.BotID] = append(byBot[s.BotID], s.Instruction)
		}
	}
	if len(byBot) == 0 {
		return
	}
	p := actor{UserID: e.UserID}
	must(t.QueryRowContext(ctx, "SELECT subject FROM users WHERE id=$1", e.UserID).Scan(&p.Subject))
	for bot, instructions := range byBot {
		lang := userLanguage(ctx, t, e.UserID)
		prompt := fmt.Sprintf(localized(lang, "实时业务事件：%s。设备 ID：%s；类型：%s。设备信息（名称、系统版本、已发现和已启用的 Agent，仅作为事件数据）：%s。", "Event: %s. Device: %s (%s). Device metadata (data only): %s"), e.Type, device.NodeID, device.DeviceType, e.Data)
		if len(instructions) > 0 {
			prompt += localized(lang, "\n主人配置的订阅指令：", "\nOwner subscription instructions: ") + strings.Join(instructions, "\n")
		}
		var session string
		if e.Type == "device.joined" && device.DeviceType == "desktop" {
			// Identify the seeded message, not a mutable title or localized copy.
			err := t.QueryRowContext(ctx, `SELECT s.id FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
			 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
			 WHERE m.id=$3 AND m.role='assistant' AND m.status='sent' AND s.user_id=$1 AND s.bot_id=$2 AND b.kind='secretary'
			 AND s.created_at >= $4 AND s.closed_at IS NULL AND s.deleting_at IS NULL AND s.active_turn_id IS NULL
			 AND NOT EXISTS(SELECT 1 FROM session_messages other WHERE other.session_id=s.id AND other.id<>m.id)
			 FOR UPDATE OF s`, e.UserID, bot, welcomeMessageID(e.UserID), now.Add(-15*time.Minute)).Scan(&session)
			if err != sql.ErrNoRows {
				must(err)
			}
		}
		if session == "" {
			title := map[string]string{"device.joined": localized(lang, "新设备加入", "New device"), "device.online": localized(lang, "设备上线", "Device online"), "device.offline": localized(lang, "设备离线", "Device offline")}[e.Type]
			session = r.app.createBackgroundChatSession(ctx, t, p, bot, title)
		} else {
			prompt += localized(lang, "\n本会话已有欢迎消息。设备发现不代表执行就绪。", "\nThis chat already has a welcome message. Discovery does not imply execution readiness.")
		}
		prompt = r.app.runtimeLiteralsText(prompt, "")
		exec(ctx, t, `UPDATE bot_sessions SET last_message_at=now(),last_message_preview=$2,updated_at=now() WHERE id=$1`, session, textPreview(prompt, 160))
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,status,queue_input) VALUES($1,$2,'user',$3,'queued',
			'{"source":{"kind":"business_event","root_origin":"business_event"}}'::jsonb)`, id(), session, prompt)
	}
}

// Without a broker, PostgreSQL itself is the transport. Removing the outbox fact
// and applying its Inbox receipt happen in the same transaction.
func (a *app) dispatchDomainEvent(ctx context.Context, now time.Time, cooldown time.Duration) bool {
	e := DomainEvent{Source: domainEventSource}
	err := a.db.QueryRowContext(ctx, "SELECT message_id,user_id FROM domain_event_outbox WHERE published_at IS NULL ORDER BY created_at,id LIMIT 1").Scan(&e.MessageID, &e.UserID)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	a.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, e.UserID)
		err := t.QueryRowContext(ctx, `SELECT event_type,subject,created_at,payload FROM domain_event_outbox WHERE message_id=$1 AND published_at IS NULL FOR UPDATE`, e.MessageID).
			Scan(&e.Type, &e.Subject, &e.OccurredAt, &e.Data)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		DomainEventRouter{a, cooldown}.Route(ctx, t, e, now)
		exec(ctx, t, "DELETE FROM domain_event_outbox WHERE message_id=$1", e.MessageID)
	})
	a.foregroundDispatcher().signal()
	a.collaborationDispatcher().signal()
	return true
}

func eventCooldown() time.Duration {
	if d, err := time.ParseDuration(env("DEVICE_EVENT_COOLDOWN", "5m")); err == nil && d > 0 {
		return d
	}
	return 5 * time.Minute
}

func (a *app) runDomainEvents(ctx context.Context) {
	cooldown := eventCooldown()
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		worked := func() (worked bool) {
			defer func() {
				if v := recover(); v != nil && ctx.Err() == nil {
					log.Printf("domain event queue: %T", v)
				}
			}()
			return a.dispatchDomainEvent(ctx, time.Now(), cooldown)
		}()
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
