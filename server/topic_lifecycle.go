package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

type topicOutcome struct {
	ID       string `json:"session_id"`
	Status   string `json:"status"`
	Reason   string `json:"reason,omitempty"`
	title    string
	previous string
}

type topicSnapshot struct {
	active   bool
	Title    string
	Activity struct {
		Workers int `json:"running_workers"`
	} `json:"runtime_activity"`
	Main    bool   `json:"is_main"`
	Pending bool   `json:"needs_you"`
	Status  string `json:"topic_status"`
}

func lockedTopic(ctx context.Context, t *sql.Tx, p actor, key string) (row topicSnapshot) {
	row.active, _ = lockChatSession(ctx, t, p, key)
	must(json.Unmarshal(one(ctx, t, topicSelect, p.UserID, key), &row))
	return
}

func (o *topicOutcome) inspect(ctx context.Context, t *sql.Tx, c callContext, mode string) string {
	if lookupTopicBot(ctx, t, c.Actor, o.ID) != c.Bot {
		return "unavailable"
	}
	row := lockedTopic(ctx, t, c.Actor, o.ID)
	switch {
	case row.Main:
		return "main_session"
	case o.previous != "" && o.previous != row.Status:
		return "status_changed"
	case o.previous != "" && row.Title != o.title:
		return "title_changed"
	case mode == "restore" && row.Status != "archived":
		return "already_active"
	case mode == "archive" && row.Status == "archived":
		return "already_archived"
	case mode != "restore":
		if row.active {
			return "active_turn"
		}
		if row.Activity.Workers > 0 {
			return "device_job"
		}
		if row.Pending {
			return "pending_decision"
		}
		if !sessionCanClose(ctx, t, c.Actor.UserID, o.ID) {
			return "active_work"
		}
	}
	o.title, o.previous = row.Title, row.Status
	return ""
}

func (a *app) manageTopics(ctx context.Context, c callContext, r *http.Request, envelope, i input) any {
	mode := i.raw("mode")
	var ids []string
	must(json.Unmarshal(i["session_ids"], &ids))
	rows := make([]topicOutcome, len(ids))
	names := []string{}
	receipt := toolIntent(ctx)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		requireTopicTurn(ctx, t, c)
		require(receipt.lookup(ctx, t) == "", 409, "duplicate topic operation")
		seen := map[string]bool{}
		mask := a.sourceMask(ctx, t, c.Actor.UserID)
		for n, key := range ids {
			safeID(key)
			require(!seen[key], 400, "duplicate session_id")
			seen[key] = true
			o := &rows[n]
			o.ID, o.Status = key, "skipped"
			o.Reason = o.inspect(ctx, t, c, mode)
			if o.Reason == "" && mode != "restore" {
				names = append(names, fmt.Sprintf("%q (%s)", a.searchRedact(mask.text(o.title)), key))
			}
		}
		// Reserve even denied and no-op calls. A delayed retry must never
		// see a different target set or undo a later owner action.
		receipt.save(ctx, t, id())
	})
	if len(names) > 0 {
		zh, en := "归档话题", "Archive topics"
		if mode == "delete" {
			zh, en = "永久删除话题（不可恢复）", "Permanently delete topics (irreversible)"
		}
		suffix := fmt.Sprintf(" · %d\n%s", len(names), strings.Join(names, "\n"))
		var args any
		must(json.Unmarshal(envelope["input"], &args))
		hash := digest(string(mustJSON(map[string]any{"action": "topics.manage", "input": args})))
		w := &toolResponse{headers: http.Header{}}
		a.approveTool(w, ctx, c, "", input{"operation": jsonString("tool"), "target": jsonString("skiff"), "action": envelope["action"], "args_digest": jsonString(hash), "item_digest": jsonString(receipt.key)}, zh+suffix, en+suffix)
		var answer input
		must(json.Unmarshal(w.Bytes(), &answer))
		require(answer.str("status") == "allowed", 403, "approval denied or expired")
		r.Header.Set("X-Skiff-Approval", answer.str("approval_id"))
		r.Header.Set("X-Skiff-Item", receipt.key)
		// Consume the one-use proof before starting attachment cleanup.
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, c.Actor.UserID)
			requireTopicTurn(ctx, t, c)
			consumeApproval(ctx, t, c, envelope, r)
		})
	}
	for n := range rows {
		if rows[n].Reason == "" {
			rows[n].apply(ctx, a, c, mode)
		}
	}
	return map[string]any{"mode": mode, "items": rows}
}

func (o *topicOutcome) apply(ctx context.Context, a *app, c callContext, mode string) {
	defer func() {
		if v := recover(); v != nil {
			e, ok := v.(apiError)
			if !ok {
				panic(v)
			}
			if o.Reason == "" {
				switch e.status {
				case 403, 404:
					o.Reason = "unavailable"
				case 409:
					o.Reason = "conflict"
				default:
					o.Status, o.Reason = "failed", "operation_failed"
				}
			}
		}
	}()
	guard := func(t *sql.Tx) {
		requireTopicTurn(ctx, t, c)
		o.Reason = o.inspect(ctx, t, c, mode)
		require(o.Reason == "", 409, "topic changed")
	}
	if mode == "delete" {
		a.deleteCheckedSession(ctx, c.Actor, o.ID, nil, guard)
	} else {
		a.changeTopic(ctx, c.Actor, o.ID, mode == "archive", guard)
	}
	o.Status = "success"
}
