package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// asyncOperation describes an account-scoped job independently of HTTP and
// notification storage. New operations can reuse the failure/success hooks.
type asyncOperation struct {
	kind, resourceType, resourceID, resourceName string
	retryAction                                  string
	retryPayload                                 map[string]string
	notificationID                               string
	deletingAt                                   time.Time
}

func deletionOperation(kind, key, name string) asyncOperation {
	return asyncOperation{
		kind: kind + ".delete", resourceType: kind, resourceID: key, resourceName: name,
		retryAction: kind + ".delete", retryPayload: map[string]string{kind + "_id": key, kind + "_name": name},
	}
}

func (o asyncOperation) failureTitles() (string, string) {
	switch o.kind {
	case "bot.delete":
		return "删除派派「" + o.resourceName + "」失败", "Could not delete Pai " + fmt.Sprintf("%q", o.resourceName)
	case "session.delete":
		return "删除会话「" + o.resourceName + "」失败", "Could not delete conversation " + fmt.Sprintf("%q", o.resourceName)
	case "webhook.failed":
		return "入站 Webhook「" + o.resourceName + "」执行失败", "Inbound Webhook failed: " + o.resourceName
	case "schedule.failed":
		return "定时任务「" + o.resourceName + "」执行失败", "Scheduled task failed: " + o.resourceName
	case "project.memory_sync":
		return "同步项目记忆失败", "Could not sync project memory"
	default:
		return "操作失败", "Operation failed"
	}
}

type asyncFailure struct{ code, message, messageEN string }

func operationFailure(v any) asyncFailure {
	if e, ok := v.(apiError); ok {
		switch {
		case e.message == activeWorkersError:
			return asyncFailure{"ACTIVE_WORKERS_EXIST", "仍有任务正在执行，请等待完成或停止后再重试。", "Tasks are still running. Wait for them to finish or stop them before retrying."}
		case strings.HasPrefix(e.message, "ATTACHMENT_CLEANUP_FAILED:"):
			return asyncFailure{"ATTACHMENT_CLEANUP_FAILED", "附件原件清理失败，请稍后重试。", "Could not remove the original attachments. Please retry later."}
		case strings.HasPrefix(e.message, "STORAGE_CLEANUP_FAILED:"):
			return asyncFailure{"STORAGE_CLEANUP_FAILED", "本地文件清理失败，请稍后重试。", "Could not clean up local files. Please retry later."}
		}
	}
	return asyncFailure{"INTERNAL_ERROR", "操作未完成，请稍后重试。", "The operation could not be completed. Please retry later."}
}

const notificationsQuery = `SELECT * FROM user_notifications WHERE user_id=$1 AND ($2='all' OR status='pending') ORDER BY updated_at DESC,id`

func pendingNotifications(ctx context.Context, q querier, user string) json.RawMessage {
	return many(ctx, q, notificationsQuery, user, "pending")
}

func (a *app) listNotifications(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, user := r.Context(), who(r).UserID
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "pending"
	}
	require(status == "pending" || status == "all", 400, "invalid notification status")
	// Pending is authoritative, just like the workspace. Only history is
	// capped. A single statement keeps the count and list on the same snapshot.
	jsonOut(w, 200, one(ctx, a.db, `SELECT
		(SELECT COALESCE(json_agg(n),'[]') FROM (`+notificationsQuery+` LIMIT CASE WHEN $2='all' THEN 100 END) n) AS notifications,
		(SELECT count(*) FROM user_notifications WHERE user_id=$1 AND status='pending') AS pending_count`, user, status))
}

// Serialize notification transitions and claims without holding the account
// authorization lock during a slow remote attachment deletion.
func notificationLock(ctx context.Context, t *sql.Tx, user string) {
	exec(ctx, t, `SELECT pg_advisory_xact_lock(hashtextextended($1,2))`, user)
}

func emitNotification(ctx context.Context, t *sql.Tx, user, key, eventType string) {
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
		SELECT $3,user_id,'notification',id,to_jsonb(n) FROM user_notifications n WHERE user_id=$1 AND id=$2`, user, key, eventType)
}

func (o asyncOperation) pendingID(ctx context.Context, t *sql.Tx, user string) string {
	var key string
	err := t.QueryRowContext(ctx, `SELECT id FROM user_notifications WHERE user_id=$1 AND status='pending' AND kind=$2 AND retry_action=$3 AND resource_type=$4 AND resource_id=$5 AND ($6='' OR id=$6) ORDER BY updated_at DESC LIMIT 1`,
		user, o.kind, o.retryAction, o.resourceType, o.resourceID, o.notificationID).Scan(&key)
	if err != sql.ErrNoRows {
		must(err)
	}
	return key
}

// Called with notificationLock, including by future project.memory_sync jobs.
// Only failures create records; repeated failures update the pending record.
func (o asyncOperation) recordFailure(ctx context.Context, t *sql.Tx, user string, reason asyncFailure) {
	title, titleEN := o.failureTitles()
	payload, err := json.Marshal(o.retryPayload)
	must(err)
	if o.retryPayload == nil {
		payload = []byte("{}")
	}
	key := o.pendingID(ctx, t, user)
	if key == "" && o.notificationID != "" {
		o.notificationID = ""
		key = o.pendingID(ctx, t, user)
	}
	if key == "" {
		key = id()
		exec(ctx, t, `INSERT INTO user_notifications(user_id,id,kind,title,title_en,message,message_en,error_code,resource_type,resource_id,resource_name,retry_action,retry_payload)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`,
			user, key, o.kind, title, titleEN, reason.message, reason.messageEN, reason.code, o.resourceType, o.resourceID, o.resourceName, o.retryAction, string(payload))
		emitNotification(ctx, t, user, key, "notification.created")
	} else {
		exec(ctx, t, `UPDATE user_notifications SET title=$3,title_en=$4,message=$5,message_en=$6,error_code=$7,resource_name=$8,retry_payload=$9,attempts=attempts+1,updated_at=now() WHERE user_id=$1 AND id=$2`,
			user, key, title, titleEN, reason.message, reason.messageEN, reason.code, o.resourceName, string(payload))
		emitNotification(ctx, t, user, key, "notification.updated")
	}
}

// Complete the operation and its notification/Toast in the same transaction.
func (o asyncOperation) complete(ctx context.Context, t *sql.Tx, user string) {
	title, titleEN := "操作已完成", "Operation completed"
	message, messageEN := title, titleEN
	switch o.kind {
	case "bot.delete", "session.delete":
		title, titleEN = "已删除「"+o.resourceName+"」", "Deleted "+fmt.Sprintf("%q", o.resourceName)
		if o.kind == "bot.delete" {
			message, messageEN = "派派及其附件已清理。", "The Pai and its attachments have been removed."
		} else {
			message, messageEN = "会话及其附件已清理。", "The conversation and its attachments have been removed."
		}
	case "schedule.failed":
		title, titleEN = "定时任务执行成功", "Scheduled task succeeded"
		message, messageEN = title, titleEN
	case "project.memory_sync":
		title, titleEN = "项目记忆已同步", "Project memory synced"
		message, messageEN = title, titleEN
	}
	payload := map[string]string{"kind": o.kind, "title": title, "title_en": titleEN,
		"message": message, "message_en": messageEN, "resource_type": o.resourceType, "resource_id": o.resourceID, "resource_name": o.resourceName}
	if key := o.pendingID(ctx, t, user); key != "" {
		exec(ctx, t, `UPDATE user_notifications SET status='resolved',resolved_at=now(),updated_at=now() WHERE user_id=$1 AND id=$2`, user, key)
		emitNotification(ctx, t, user, key, "notification.updated")
		payload["resolved_notification_id"] = key
	}
	data, err := json.Marshal(payload)
	must(err)
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('toast',$1,$2,$3,$4)`, user, o.resourceType, o.resourceID, string(data))
}

// Transfer failures are separate non-retryable notifications; the original
// file stays on the sending device, so the server cannot automatically retry.
func transferFailureEnglish(reason string) string {
	switch reason {
	case protocol.TransferFailure:
		return "Direct connection failed. Check both networks and retry."
	case "建立连接超时，请检查双方网络后重试。":
		return "Connection timed out. Check both networks and try again."
	case "传输超时，请检查双方网络后重试。":
		return "File transfer timed out. Check both networks and try again."
	case "连接已中断，请检查双方网络后重试。":
		return "Connection interrupted. Check both networks and try again."
	case "设备连接已断开，请重新连接后重试。":
		return "Device connection lost. Reconnect and try again."
	case "无法读取所选文件，请重新选择。":
		return "Cannot read the selected file. Select it again."
	case "无法保存接收的文件，请检查接收目录和可用空间。":
		return "Cannot save the received file. Check the receiving folder and available space."
	case "目标设备不可用，请确认设备在线后重试。":
		return "Target device unavailable. Check that it is online and retry."
	case "目标设备暂时无法接收文件，请稍后重试。":
		return "The target cannot accept the file right now. Try again later."
	case "对方已结束传输。":
		return "The other device ended the transfer."
	case "文件传输中断，请重新发送。":
		return "File transfer interrupted. Send it again."
	case protocol.TransferPermissionFailure:
		return "The target device cannot write to the receive directory. Check folder permissions or change the directory in settings."
	case protocol.TransferStorageFull:
		return "The target device is out of disk space. Free up space and try again."
	case protocol.TransferFilesystemFailure:
		return "The receive directory is not writable or the filesystem failed. Check the folder and disk."
	case protocol.TransferChecksumFailure:
		return "File size or SHA-256 verification failed."
	case protocol.TransferDataFailure:
		return "The file data is incomplete or invalid. Send the file again."
	case protocol.TransferFilenameFailure:
		return "Could not choose an available filename. Clean up the receive directory and try again."
	case protocol.TransferBusy:
		return "The target device is receiving other files."
	default:
		return "The transfer failed. Check the target device and connection, then send the file again."
	}
}

func (a *app) recordTransferFailure(ctx context.Context, transfer transferEntry) {
	if a.db == nil {
		return
	}
	// An interrupted HTTP request must not discard its terminal notification.
	// A stable key makes persistence idempotent even after an uncertain commit.
	for attempt := 0; attempt < 3; attempt++ {
		if a.tryRecordTransferFailure(ctx, transfer) {
			return
		}
		if attempt < 2 {
			time.Sleep(time.Second)
		}
	}
}
func (a *app) tryRecordTransferFailure(ctx context.Context, transfer transferEntry) (ok bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			log.Printf("could not persist transfer failure %s: %v", transfer.ID, v)
		}
	}()
	tx(ctx, a.db, func(t *sql.Tx) {
		notificationLock(ctx, t, transfer.UserID)
		res, err := t.ExecContext(ctx, `INSERT INTO user_notifications(user_id,id,kind,title,title_en,message,message_en,error_code,resource_type,resource_id,resource_name,retry_action,retry_payload)
			VALUES($1,$2,'transfer.failed',$3,$4,$5,$6,'TRANSFER_FAILED','transfer',$2,$7,'','{}'::jsonb) ON CONFLICT(user_id,id) DO NOTHING`,
			transfer.UserID, transfer.ID, "发送「"+transfer.FileName+"」到 "+transfer.TargetName+" 失败",
			"Failed to send \""+transfer.FileName+"\" to "+transfer.TargetName, transfer.ErrorMessage, transferFailureEnglish(transfer.ErrorMessage), transfer.FileName)
		must(err)
		count, err := res.RowsAffected()
		must(err)
		if count > 0 {
			emitNotification(ctx, t, transfer.UserID, transfer.ID, "notification.created")
		}
	})
	return true
}

func asyncRequested(r *http.Request) bool {
	if r.URL.Query().Get("async") == "1" {
		return true
	}
	for _, pref := range r.Header.Values("Prefer") {
		for _, token := range strings.Split(pref, ",") {
			if strings.EqualFold(strings.TrimSpace(strings.SplitN(token, ";", 2)[0]), "respond-async") {
				return true
			}
		}
	}
	return false
}

const deletionInProgress = "DELETION_IN_PROGRESS: 正在删除，请稍候"

// Only a short metadata transaction is needed to accept a job. The database
// marker prevents duplicate execution across HTTP requests.
func (a *app) claimDeletion(ctx context.Context, t *sql.Tx, p actor, kind, key string) asyncOperation {
	var name, botKind string
	var deleting bool
	var deletingAt time.Time
	switch kind {
	case "bot":
		require(!exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
		must(t.QueryRowContext(ctx, `SELECT name,kind,deleting_at IS NOT NULL FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL FOR UPDATE`, p.UserID, key).Scan(&name, &botKind, &deleting))
		require(botKind != "secretary", 403, "SECRETARY_PROTECTED: 艾拉是受保护的默认派派，无法删除")
		require(!deleting && !exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND deleting_at IS NOT NULL`, p.UserID, key), 409, deletionInProgress)
		must(t.QueryRowContext(ctx, `UPDATE bots SET deleting_at=clock_timestamp() WHERE user_id=$1 AND id=$2 RETURNING deleting_at`, p.UserID, key).Scan(&deletingAt))
	case "session":
		require(!exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND session_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
		must(t.QueryRowContext(ctx, `SELECT s.title,(s.deleting_at IS NOT NULL OR b.deleting_at IS NOT NULL)
			FROM bot_sessions s JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
			WHERE s.user_id=$1 AND s.id=$2 AND b.deleted_at IS NULL FOR UPDATE OF s`, p.UserID, key).Scan(&name, &deleting))
		require(!deleting, 409, deletionInProgress)
		must(t.QueryRowContext(ctx, `UPDATE bot_sessions SET deleting_at=clock_timestamp() WHERE user_id=$1 AND id=$2 RETURNING deleting_at`, p.UserID, key).Scan(&deletingAt))
	default:
		fail(400, "unsupported retry action")
	}
	op := deletionOperation(kind, key, name)
	op.deletingAt = deletingAt
	return op
}

func (a *app) acceptDeletion(w http.ResponseWriter, r *http.Request, kind, key string) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	var op asyncOperation
	tx(ctx, a.db, func(t *sql.Tx) {
		notificationLock(ctx, t, p.UserID)
		op = a.claimDeletion(ctx, t, p, kind, key)
	})
	go a.runAsyncOperation(p, op)
	jsonOut(w, 202, map[string]string{"status": "accepted", kind + "_id": key, kind + "_name": op.resourceName})
}

func (a *app) retryNotification(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	var op asyncOperation
	var scheduleQueued bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		notificationLock(ctx, t, p.UserID)
		var action, status, kind, resourceType, resource, name string
		must(t.QueryRowContext(ctx, `SELECT retry_action,status,kind,resource_type,resource_id,resource_name FROM user_notifications WHERE user_id=$1 AND id=$2`, p.UserID, key).Scan(&action, &status, &kind, &resourceType, &resource, &name))
		require(status == "pending", 409, "notification is no longer pending")
		switch action {
		case "":
			fail(400, "notification cannot be retried automatically")
		case "schedule.run":
			require(kind == "schedule.failed" && resourceType == "schedule", 409, "invalid notification retry target")
			safeID(resource)
			if !exists(ctx, t, `SELECT 1 FROM scheduled_tasks WHERE user_id=$1 AND id=$2`, p.UserID, resource) {
				resolveScheduleNotifications(ctx, t, p.UserID, resource)
				return
			}
			a.requestScheduleRun(ctx, t, p.UserID, resource, true)
			scheduleQueued = true
		case "bot.delete", "session.delete":
			require(kind == action && resourceType == strings.TrimSuffix(action, ".delete"), 409, "invalid notification retry target")
			safeID(resource)
			query := "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL"
			if resourceType == "session" {
				query = "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2"
			}
			if !exists(ctx, t, query, p.UserID, resource) {
				// The resource may have been removed by a later synchronous
				// deletion (or a member's session cascade). The retry is
				// already satisfied and must not leave an unresolvable red dot.
				op = deletionOperation(resourceType, resource, name)
				op.notificationID = key
				op.complete(ctx, t, p.UserID)
				return
			}
			op = a.claimDeletion(ctx, t, p, resourceType, resource)
			op.notificationID = key
		default:
			fail(409, "notification cannot be retried")
		}
	})
	if scheduleQueued {
		a.scheduler().signal()
	}
	if !op.deletingAt.IsZero() {
		go a.runAsyncOperation(p, op)
	}
	jsonOut(w, 202, map[string]string{"status": "accepted", "notification_id": key})
}

func (a *app) dismissNotification(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	var notification json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		notificationLock(ctx, t, p.UserID)
		var status string
		must(t.QueryRowContext(ctx, `SELECT status FROM user_notifications WHERE user_id=$1 AND id=$2`, p.UserID, key).Scan(&status))
		require(status == "pending", 409, "notification is no longer pending")
		exec(ctx, t, `UPDATE user_notifications SET status='dismissed',resolved_at=now(),updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, key)
		emitNotification(ctx, t, p.UserID, key, "notification.updated")
		notification = one(ctx, t, `SELECT * FROM user_notifications WHERE user_id=$1 AND id=$2`, p.UserID, key)
	})
	jsonOut(w, 200, notification)
}

func (a *app) runAsyncOperation(p actor, op asyncOperation) {
	// Detached from the request: accepting a job is not tied to a client's
	// HTTP connection. Give storage/worker leases time to finish.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			log.Printf("async operation %s failed for %s: %T", op.kind, op.resourceID, v)
			// A failed operation must clear its marker and publish the error
			// together, even if the original operation context expired.
			a.finishAsyncFailure(p.UserID, op, operationFailure(v))
		}
	}()
	switch op.kind {
	case "bot.delete":
		a.deleteMember(ctx, p, op.resourceID, &op)
	case "session.delete":
		a.deleteSession(ctx, p, op.resourceID, &op)
	default:
		panic("unsupported async operation")
	}
}

func (a *app) finishAsyncFailure(user string, op asyncOperation, reason asyncFailure) {
	// Retrying a transient DB outage is safe: the marker identifies this
	// particular accepted deletion, so a lost COMMIT reply cannot increment
	// attempts twice or reset a subsequent deletion's marker.
	for attempt := 0; attempt < 3; attempt++ {
		if a.tryPersistAsyncFailure(user, op, reason) {
			return
		}
		if attempt < 2 {
			time.Sleep(time.Second)
		}
	}
}

func (a *app) tryPersistAsyncFailure(user string, op asyncOperation, reason asyncFailure) (ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	defer func() {
		if v := recover(); v != nil {
			log.Printf("could not persist async operation failure %s: %T", op.kind, v)
		}
	}()
	a.persistAsyncFailure(ctx, user, op, reason)
	return true
}

func (a *app) persistAsyncFailure(ctx context.Context, user string, op asyncOperation, reason asyncFailure) {
	tx(ctx, a.db, func(t *sql.Tx) {
		notificationLock(ctx, t, user)
		var res sql.Result
		var err error
		switch op.kind {
		case "bot.delete":
			res, err = t.ExecContext(ctx, `UPDATE bots SET deleting_at=NULL WHERE user_id=$1 AND id=$2 AND deleting_at=$3`, user, op.resourceID, op.deletingAt)
		case "session.delete":
			res, err = t.ExecContext(ctx, `UPDATE bot_sessions SET deleting_at=NULL WHERE user_id=$1 AND id=$2 AND deleting_at=$3`, user, op.resourceID, op.deletingAt)
		}
		must(err)
		if res != nil {
			changed, err := res.RowsAffected()
			must(err)
			if changed == 0 {
				// Already completed or recorded by a previous attempt.
				return
			}
		}
		op.recordFailure(ctx, t, user, reason)
	})
}

// The business server's startup recovery fences in-flight work. Deletion
// markers left by a restart become retryable failures, not stuck UI state.
// Do not automatically replay destructive work that was interrupted.
func (a *app) recoverAsyncDeletions(ctx context.Context) {
	var pending []struct {
		User       string    `json:"user_id"`
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Kind       string    `json:"kind"`
		DeletingAt time.Time `json:"deleting_at"`
	}
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id,id,name,'bot' AS kind,deleting_at FROM bots WHERE deleting_at IS NOT NULL
		UNION ALL SELECT user_id,id,title,'session',deleting_at FROM bot_sessions WHERE deleting_at IS NOT NULL`), &pending))
	for _, row := range pending {
		op := deletionOperation(row.Kind, row.ID, row.Name)
		op.deletingAt = row.DeletingAt
		a.persistAsyncFailure(ctx, row.User, op, asyncFailure{"OPERATION_INTERRUPTED", "删除操作中断，请重试。", "Deletion was interrupted. Please retry."})
	}
}
