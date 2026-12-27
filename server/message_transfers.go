package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func (item *resourceItem) finish(code string) {
	item.Error, item.Status, item.Retryable = code, "failed", false
	switch code {
	case "":
		item.Status = "completed"
	case "CANCELED":
		item.Status = "canceled"
		item.Retryable = true
	case "NODE_OFFLINE", "INTERRUPTED", "BUSY", "CONFLICT", "NOT_FOUND", "CLOUD_STORAGE_QUOTA_EXCEEDED":
		item.Retryable = true
	}
}

func (card *resourceCard) settle() {
	success, canceled := 0, false
	for _, item := range card.Items {
		switch item.Status {
		case "pending", "running":
			return
		case "completed":
			success++
		case "canceled":
			canceled = true
		}
	}
	switch {
	case success == len(card.Items):
		card.Status = "completed"
	case success > 0:
		card.Status = "partial"
	case canceled:
		card.Status = "canceled"
	default:
		card.Status = "failed"
	}
}

func (rec *resourceRecord) control(action string, rev int64) {
	card := &rec.Card
	require(card.Kind == "transfer" && int64(card.Rev) == rev && rec.Committing == "", 409, "CONFLICT: stale transfer")
	switch action {
	case "cancel":
		require(card.Status == "pending" || card.Status == "running", 409, "CONFLICT: transfer ended")
		for i := range card.Items {
			item := &card.Items[i]
			if item.Status == "pending" || item.Status == "running" {
				item.finish("CANCELED")
			}
		}
		card.settle()
	case "confirm":
		require(card.Status == "pending", 409, "CONFLICT: transfer not pending")
		card.Status = "running"
	case "retry":
		require(card.Status == "failed" || card.Status == "partial" || card.Status == "canceled", 409, "CONFLICT: not retryable")
		count := 0
		for i := range card.Items {
			item := &card.Items[i]
			if !item.Retryable || item.Status != "failed" && item.Status != "canceled" || item.Error == "SOURCE_RETAINED" || item.Error == "DELIVERY_UNKNOWN" {
				continue
			}
			item.Done, item.Error, item.Status, item.Retryable = 0, "", "pending", false
			count++
		}
		require(count > 0, 409, "CONFLICT: no retryable files")
		card.Status = "running"
		if card.Operation == "move" {
			card.Status = "pending"
		}
	default:
		fail(404, "NOT_FOUND: unknown operation")
	}
}

func (a *app) controlTransfer(w http.ResponseWriter, r *http.Request, p actor, key string) {
	ctx, i := r.Context(), readInput(w, r)
	require(len(i) == 1, 400, "expected rev")
	var rec resourceRecord
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		rec = loadResource(ctx, t, p, key)
		rec.control(r.PathValue("action"), i.integer("rev"))
		if rec.Card.Status == "running" {
			for _, item := range rec.Card.Items {
				requireNotDraining(ctx, t, p.UserID, item.Node, rec.Card.Target)
			}
		}
		rec.update(ctx, t)
	})
	jsonOut(w, 200, rec.Card)
	if rec.Card.Status == "running" {
		go a.runTransfer(p, rec)
	}
}

// The same revision fences cancellation, retries and late replies. An attempted
// publish is durable before the destination can see it; never replay an unknown result.
func (a *app) saveTransfer(p actor, rec *resourceRecord) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		current := loadResource(ctx, t, p, rec.Card.ID)
		require(current.Card.Rev == rec.Card.Rev && current.Card.Status == "running", 409, "CANCELED: transfer superseded")
		rec.update(ctx, t)
	})
}

func (a *app) runTransfer(p actor, rec resourceRecord) {
	// Deleted sessions/accounts and concurrent controls fence this generation.
	defer func() {
		if v := recover(); v != nil {
			if e, ok := v.(apiError); !ok || e.status != 404 && e.status != 409 {
				log.Print("message transfer interrupted during state update")
			}
		}
	}()
	for i := range rec.Card.Items {
		item := &rec.Card.Items[i]
		if item.Status != "pending" {
			continue
		}
		item.Status = "running"
		a.saveTransfer(p, &rec)
		code := a.transferItem(p, &rec, i)
		item.finish(code)
		rec.Committing = ""
		rec.Card.settle()
		a.saveTransfer(p, &rec)
	}
}

func transferError(v any) string {
	if e, ok := v.(apiError); ok {
		code, _, _ := strings.Cut(e.message, ":")
		switch code {
		case "NODE_OFFLINE", "NOT_FOUND", "CLOUD_STORAGE_QUOTA_EXCEEDED", "FILE_CHANGED", "TOO_LARGE", "ACCESS_REVOKED", "CONFLICT", "BUSY", "UNSUPPORTED", "CANCELED", "SOURCE_RETAINED", "DELIVERY_UNKNOWN":
			return code
		}
	}
	return "INTERRUPTED"
}

func (a *app) transferItem(p actor, rec *resourceRecord, idx int) (failure string) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	card, item, src := &rec.Card, &rec.Card.Items[idx], rec.Sources[idx]
	uncertain := ""
	defer func() {
		if e := recover(); e != nil {
			failure = transferError(e)
			if uncertain != "" && failure != "BUSY" && failure != "CONFLICT" && failure != "CLOUD_STORAGE_QUOTA_EXCEEDED" {
				failure = uncertain
			}
		}
	}()
	target, _, _ := a.resourceNode(ctx, p, card.Target, rec.TargetStamp)
	t := &protocol.Transfer{ID: id(), FileName: item.Name, FileSize: item.Size, SHA256: src.SHA256}
	if card.Operation != "copy" {
		require(!target.TrustedCloud && !a.checkResource(ctx, p, rec, idx).TrustedCloud, 403, "ACCESS_REVOKED: copy required")
	}
	request := protocol.Message{UserID: p.UserID, NodeID: card.Target, SessionID: rec.Session, Transfer: t}
	call := func(op string, data []byte) protocol.Message {
		n, _, _ := a.resourceNode(ctx, p, card.Target, rec.TargetStamp)
		require(n == target, 409, "NODE_OFFLINE: target reconnected")
		request.Resource = &protocol.ResourceRPC{Op: op, Offset: item.Done}
		request.Data = data
		return resourceRPC(ctx, target, request)
	}
	call("begin", nil)
	published := false
	defer func() {
		if published {
			return
		}
		defer func() { _ = recover() }()
		call("abort", nil)
	}()
	last := time.Now()
	a.streamResource(ctx, p, rec, idx, func(data []byte) {
		if len(data) == 0 {
			return
		}
		out := call("write", data)
		require(out.Resource != nil && out.Resource.Offset == item.Done+int64(len(data)), 409, "INTERRUPTED: invalid offset")
		item.Done = out.Resource.Offset
		if time.Since(last) >= 300*time.Millisecond || item.Done == item.Size {
			a.saveTransfer(p, rec)
			last = time.Now()
		}
	})
	require(item.Done == item.Size, 409, "INTERRUPTED: short write")
	rec.Committing = item.ID
	a.saveTransfer(p, rec)
	source := a.checkResource(ctx, p, rec, idx)
	uncertain = "DELIVERY_UNKNOWN"
	// Only an explicit negative response is safe to retry after commit.
	ack := call("commit", nil).Transfer
	published = true
	require(ack != nil && ack.ID == t.ID && ack.FileSize == t.FileSize && ack.SHA256 == t.SHA256 && ack.FileName == t.FileName, 409, "DELIVERY_UNKNOWN: missing receipt")
	if card.Operation == "move" {
		uncertain = "SOURCE_RETAINED"
		require(a.checkResource(ctx, p, rec, idx) == source, 409, "NODE_OFFLINE: source reconnected")
		n, _, _ := a.resourceNode(ctx, p, card.Target, rec.TargetStamp)
		require(n == target && ctx.Err() == nil && time.Until(p.Expires) > 15*time.Second && min(source.expiresAt.Load(), target.expiresAt.Load()) > time.Now().Add(15*time.Second).UnixNano(), 403, "ACCESS_REVOKED: transfer authority expired")
		uncertain = "DELIVERY_UNKNOWN"
		reply := source.deviceRPC(ctx, protocol.Message{Type: protocol.ResourceRequest, Resource: &protocol.ResourceRPC{Op: "remove", Root: src.Root, Activity: src.Activity, Path: src.Path, Identity: src.Identity, Deadline: time.Now().Add(10 * time.Second).UnixMilli()}, Transfer: t}, 15*time.Second, "NODE")
		if reply.Error != "" {
			return "SOURCE_RETAINED"
		}
		require(reply.Transfer != nil && reply.Transfer.ID == t.ID, 409, "DELIVERY_UNKNOWN: missing removal receipt")
	}
	return ""
}

func interruptMessageTransfers(ctx context.Context, t *sql.Tx) {
	rows, err := t.QueryContext(ctx, `SELECT queue_input FROM session_messages WHERE queue_input @> '{"resource_card":{"kind":"transfer","status":"running"}}' FOR UPDATE`)
	must(err)
	var interrupted []resourceRecord
	for rows.Next() {
		var raw []byte
		must(rows.Scan(&raw))
		var rec resourceRecord
		must(json.Unmarshal(raw, &rec))
		interrupted = append(interrupted, rec)
	}
	must(rows.Err())
	must(rows.Close())
	for _, rec := range interrupted {
		for i := range rec.Card.Items {
			item := &rec.Card.Items[i]
			if item.ID == rec.Committing {
				item.finish("DELIVERY_UNKNOWN")
			} else if item.Status == "pending" || item.Status == "running" {
				item.finish("INTERRUPTED")
			}
		}
		rec.Committing = ""
		rec.Card.settle()
		rec.update(ctx, t)
	}
}
