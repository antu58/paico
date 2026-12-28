package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const workerProgressTimeout = 5 * time.Second

type workerProgressPending struct {
	workerID string
	replies  chan protocol.Message
}

// A reply must come over the registered connection and match BOTH the
// request nonce and the worker. Unsolicited or late replies are discarded.
func (n *nodeConn) forwardWorkerProgress(m protocol.Message) {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	pending, ok := n.progressPending[m.RequestID]
	if !ok || m.WorkerID != pending.workerID {
		return
	}
	select {
	case pending.replies <- m:
	default:
	}
}

func (n *nodeConn) readWorkerProgress(ctx context.Context, worker string) (*protocol.WorkerLiveProgress, string) {
	if !n.liveProgressSupported {
		return nil, "设备当前版本暂不支持实时进度"
	}
	ctx, cancel := context.WithTimeout(ctx, workerProgressTimeout)
	defer cancel()
	request := protocol.Message{Type: protocol.WorkerProgressRead, RequestID: id(), WorkerID: worker}
	replies := make(chan protocol.Message, 1)
	n.sessionMu.Lock()
	if n.disconnected {
		n.sessionMu.Unlock()
		return nil, "设备已断开连接"
	}
	if len(n.progressPending) >= 16 || n.progressSending >= 16 {
		n.sessionMu.Unlock()
		return nil, "设备实时进度查询繁忙，请稍后再试"
	}
	if n.progressPending == nil {
		n.progressPending = make(map[string]workerProgressPending)
	}
	n.progressPending[request.RequestID] = workerProgressPending{worker, replies}
	n.progressSending++
	n.sessionMu.Unlock()
	defer func() {
		n.sessionMu.Lock()
		delete(n.progressPending, request.RequestID)
		n.sessionMu.Unlock()
	}()
	// A busy socket writer must not delay cancellation or the five-second
	// timeout. A queued write checks its deadline before touching the socket.
	sent := make(chan error, 1)
	go func() {
		defer func() { n.sessionMu.Lock(); n.progressSending--; n.sessionMu.Unlock() }()
		n.mu.Lock()
		defer n.mu.Unlock()
		if err := ctx.Err(); err != nil {
			sent <- err
			return
		}
		// Use the normal socket deadline: a short caller deadline must not
		// cause an otherwise healthy node connection to fail.
		sent <- n.writeWorkLocked(request)
	}()
	for {
		select {
		case <-ctx.Done():
			return nil, "设备未及时返回实时进度"
		case err := <-sent:
			if err == errDevicePaused {
				panic(devicePaused(n.name))
			}
			if err != nil {
				return nil, "设备实时进度暂不可用"
			}
			sent = nil
		case m, ok := <-replies:
			if !ok {
				return nil, "设备已断开连接"
			}
			p := m.LiveProgress
			if m.Error != "" || p == nil || p.WorkerID != worker || !protocol.ValidWorkerProgressPhase(p.Phase) || p.Phase == "not_found" {
				return nil, "设备暂无该任务的实时记录"
			}
			// Enforce the transport budget again at the receiving boundary.
			b, err := json.Marshal(p)
			if err != nil || len(b) > protocol.MaxWorkerLiveProgressBytes || len(p.OutputTail) > protocol.MaxWorkerProgressTailBytes || len(p.RecentEvents) > protocol.MaxWorkerProgressEvents {
				return nil, "设备返回的实时进度格式无效"
			}
			clean := protocol.BoundWorkerLiveProgress(*p)
			return &clean, ""
		}
	}
}

type workerProgressRow struct {
	WorkerID        string                       `json:"worker_id"`
	TaskCode        *string                      `json:"task_code"`
	TaskID          *string                      `json:"task_id"`
	SessionID       *string                      `json:"session_id"`
	NodeID          string                       `json:"node_id"`
	NodeName        string                       `json:"node_name"`
	Engine          string                       `json:"engine"`
	Provider        string                       `json:"provider,omitempty"`
	Model           string                       `json:"model,omitempty"`
	Thinking        string                       `json:"thinking,omitempty"`
	Status          string                       `json:"status"`
	TaskSummary     string                       `json:"task_summary"`
	LogSummary      string                       `json:"log_summary"`
	Failure         *protocol.WorkerFailure      `json:"failure,omitempty"`
	PendingQuestion json.RawMessage              `json:"pending_question"`
	StartedAt       *time.Time                   `json:"started_at"`
	ElapsedSeconds  int64                        `json:"elapsed_seconds"`
	LiveSource      string                       `json:"live_source"`
	LiveNote        string                       `json:"live_note,omitempty"`
	LiveProgress    *protocol.WorkerLiveProgress `json:"live_progress,omitempty"`
	online          bool
	generation      string
}

const pendingWorkerDecision = `(d.user_id,d.session_id,d.task_id,d.task_epoch,d.target_id,d.payload_json#>>'{card,worker_decision,question_id}')=
 (w.user_id,w.session_id,w.task_id,w.task_epoch,w.id,w.pending_question_id) AND d.kind='worker-decision' AND d.status='pending'`

func (a *app) workerProgressRow(ctx context.Context, call callContext, worker string) (row workerProgressRow) {
	// Identical account and Pai ownership to list_workers (including the
	// receiving Pai in an authorized collaboration turn).
	var failure []byte
	err := a.db.QueryRowContext(ctx, `SELECT w.id,w.task_id,i.code,w.session_id,w.node_id,COALESCE(NULLIF(n.alias,''),n.name),w.engine,w.provider,w.model,w.thinking,w.status,left(w.task,240),
		w.log_summary,w.failure,COALESCE((d.payload_json#>'{card,worker_decision}')-'worker_id','null'::jsonb),w.started_at,
		greatest(0,floor(extract(epoch from (CASE WHEN w.status IN ('queued','running','waiting_user') THEN clock_timestamp() ELSE w.updated_at END)-w.created_at)))::bigint,
		n.online,COALESCE(n.connection_id,'')
		FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
		LEFT JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
		LEFT JOIN decisions d ON `+pendingWorkerDecision+` AND (d.expires_at IS NULL OR d.expires_at>clock_timestamp())
		WHERE w.user_id=$1 AND w.bot_id=$2 AND w.id=$3`, call.Actor.UserID, call.Bot, worker).
		Scan(&row.WorkerID, &row.TaskID, &row.TaskCode, &row.SessionID, &row.NodeID, &row.NodeName, &row.Engine, &row.Provider, &row.Model, &row.Thinking, &row.Status, &row.TaskSummary, &row.LogSummary, &failure, &row.PendingQuestion, &row.StartedAt, &row.ElapsedSeconds, &row.online, &row.generation)
	require(!errors.Is(err, sql.ErrNoRows), 403, "task access denied")
	must(err)
	row.LiveSource = "database"
	row.TaskSummary = a.receiptSafeText(row.TaskSummary)
	row.LogSummary = a.receiptSafeText(row.LogSummary)
	row.Failure = readWorkerFailure(failure, row.Status, row.LogSummary)
	if row.Failure != nil {
		row.LogSummary = row.Failure.Reason
	}
	return row
}

func (r workerProgressRow) active() bool {
	return r.Status == "queued" || r.Status == "running" || r.Status == "waiting_user"
}

func progressText(lang, text string) string {
	for zh, en := range map[string]string{"执行命令: ": "Command: ", "调用工具: ": "Tool: ", "修改文件: ": "Editing file: "} {
		if suffix, ok := strings.CutPrefix(text, zh); ok {
			return localized(lang, zh, en) + suffix
		}
	}
	return deviceFailure(lang, text)
}
func (a *app) inspectWorkerProgress(w http.ResponseWriter, ctx context.Context, call callContext, worker string) {
	lang := userLanguage(ctx, a.db, call.Actor.UserID)
	row := a.workerProgressRow(ctx, call, worker)
	if !row.active() {
		jsonOut(w, 200, row)
		return
	}
	requireDeviceWork(ctx, a.db, call.Actor.UserID, row.NodeID)
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(call.Actor.UserID, row.NodeID)]
	a.nodesMu.Unlock()
	if !row.online || n == nil || n.generation != row.generation || time.Unix(0, n.expiresAt.Load()).Before(time.Now()) {
		row.LiveNote = localized(lang, "设备离线，以下为最近记录", "Device offline. Showing the last update.")
		jsonOut(w, 200, row)
		return
	}
	progress, note := n.readWorkerProgress(ctx, worker)
	if ctx.Err() != nil {
		return
	}
	// A cancellation/result, reconnect, or permission revocation can race
	// the RPC. Reload authority after the wait and prefer the terminal row.
	require(call.Until.After(time.Now()), 401, "callback capability expired")
	requireWorkspaceTurn(ctx, a.db, call)
	row = a.workerProgressRow(ctx, call, worker)
	if row.active() {
		if progress != nil && row.online && row.generation == n.generation {
			progress.Engine = row.Engine
			row.LiveSource = "node_live"
			progress.CurrentActivity = progressText(lang, progress.CurrentActivity)
			for i, e := range progress.RecentEvents {
				progress.RecentEvents[i].Summary = progressText(lang, e.Summary)
			}
			bounded := protocol.BoundWorkerLiveProgress(*progress)
			row.LiveProgress = &bounded
		} else if note != "" {
			row.LiveNote = localized(lang, note+"，显示最近记录。查询不会中断任务。", systemMessage(lang, note)+" Showing the last update. The task is unaffected.")
		} else {
			row.LiveNote = localized(lang, "设备连接已变更，以下为最近记录", "Device connection changed. Showing the last update.")
		}
	}
	jsonOut(w, 200, row)
}
