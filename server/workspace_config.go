package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

type workspaceAction struct {
	ID          string `json:"proposal_id"`
	Action      string `json:"action"`
	Target      string `json:"target_id"`
	Node        string `json:"node_id,omitempty"`
	Engine      string `json:"engine,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Args        input  `json:"args,omitempty"`
}

func skillFingerprint(ctx context.Context, t *sql.Tx, user, key string) string {
	raw := many(ctx, t, `SELECT b.id,b.name FROM bot_skills bs JOIN bots b ON (b.user_id,b.id)=(bs.user_id,bs.bot_id)
		WHERE bs.user_id=$1 AND bs.skill_id=$2 AND b.deleted_at IS NULL ORDER BY b.id`, user, key)
	return digest(string(one(ctx, t, skillSelect+" AND s.id=$2", user, key)) + string(raw))
}

func (a *app) deviceDisableTarget(ctx context.Context, t *sql.Tx, p actor, node, engine string) (key string, enabled bool) {
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	var kind string
	err := t.QueryRowContext(ctx, "SELECT device_type FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject).Scan(&kind)
	require(err != sql.ErrNoRows, 404, "device not found")
	must(err)
	requireUnmanaged(kind, node)
	err = t.QueryRowContext(ctx, "SELECT id,enabled FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3", p.UserID, node, engine).Scan(&key, &enabled)
	require(err != sql.ErrNoRows, 404, "agent not found")
	must(err)
	require(!exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND status IN "+collaborationActive, p.UserID, node, engine), 409, "ACTIVE_WORKERS_EXIST: 该智能体仍有任务正在执行，不能关闭")
	return
}

func sessionCanClose(ctx context.Context, t *sql.Tx, user, session string) bool {
	return exists(ctx, t, `SELECT 1 FROM bot_sessions s WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL
		AND NOT s.is_main AND s.active_turn_id IS NULL
		AND NOT s.needs_you AND NOT skiff_session_pending(s.id)
		AND NOT EXISTS(SELECT 1 FROM items i WHERE i.user_id=$1 AND i.session_id=s.id AND i.status IN `+taskActive+`)
		AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.user_id=$1 AND w.session_id=s.id AND w.status IN `+collaborationActive+`)
		AND NOT EXISTS(SELECT 1 FROM task_cards c WHERE c.user_id=$1 AND (c.target_session_id=s.id OR c.origin_session_id=s.id) AND c.status IN ('pending','running'))
		AND NOT EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.status='queued')`, user, session)
}
func closeSessionTx(ctx context.Context, t *sql.Tx, user, session string) {
	exec(ctx, t, "UPDATE bot_sessions SET closed_at=clock_timestamp(),im_chat_type=NULL,im_last_activity_at=NULL,updated_at=now() WHERE user_id=$1 AND id=$2 AND closed_at IS NULL", user, session)
}
func finishWorkspaceClose(ctx context.Context, t *sql.Tx, user, session, turn string, succeeded bool) {
	if !exists(ctx, t, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND close_after_turn_id=$3", user, session, turn) {
		return
	}
	exec(ctx, t, "UPDATE bot_sessions SET close_after_turn_id=NULL WHERE user_id=$1 AND id=$2", user, session)
	if !succeeded {
		return
	}
	if sessionCanClose(ctx, t, user, session) {
		closeSessionTx(ctx, t, user, session)
	} else {
		notice := localized(userLanguage(ctx, t, user), "会话出现新的在途任务或待处理事项，未关闭。", "This chat stayed open because it has new tasks or pending decisions.")
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, notice)
		exec(ctx, t, "UPDATE bot_sessions SET last_message_at=now(),last_message_preview=$3,unread_count=unread_count+1,updated_at=now() WHERE user_id=$1 AND id=$2", user, session, notice)
	}
}

func workspaceResult(ctx context.Context, t *sql.Tx, user, session, result string) {
	changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, user, session, textPreview(result, 160))
	exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, result)
}

func (a *app) answerWorkspaceActionHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	i := readInput(w, r)
	scheduleFields(i, "proposal_id", "choice", "task_id", "activity_id", "expected_version")
	p, session, proposalID, choice := who(r), safeID(r.PathValue("id")), safeID(i.str("proposal_id")), i.str("choice")
	ctx := r.Context()
	require(choice == "confirm" || choice == "cancel", 400, "invalid confirmation choice")
	var update, folderNode *nodeConn
	var retired int
	var cleanup func()
	var action workspaceAction
	var stale bool
	result := localized(userLanguage(ctx, a.db, p.UserID), "已取消工作台配置变更。", "Workspace changes canceled.")
	cardStatus := "canceled"
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		lockProposal(ctx, t, p.UserID, session, "workspace-action", i, &action)
		require(action.ID == proposalID, 409, "workspace action changed")
		if choice == "confirm" {
			cardStatus = "confirmed"
			result = localized(userLanguage(ctx, t, p.UserID), "已完成工作台配置变更。", "Workspace settings updated.")
			switch action.Action {
			case "update_skill", "delete_skill":
				if !exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", p.UserID, action.Target) {
					stale = true
					break
				}
				if skillFingerprint(ctx, t, p.UserID, action.Target) != action.Fingerprint {
					stale = true
					break
				}
				if action.Action == "delete_skill" {
					exec(ctx, t, "DELETE FROM bot_skills WHERE user_id=$1 AND skill_id=$2", p.UserID, action.Target)
					changed(ctx, t, "UPDATE skills SET deleted_at=now() WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, action.Target)
				} else {
					_, hasBody := action.Args["content"]
					retired, cleanup = a.updateSkillTx(ctx, t, p, action.Target, action.Args, action.Args.raw("content"), "manual", "", hasBody, false)
				}
			case folderGrantAction:
				// Legacy clients render a generic confirmation without the directory list.
				require(i["expected_version"] != nil, 409, "FOLDER_GRANT_CLIENT_UPDATE: 请更新客户端以核对工作文件夹")
				folderNode, _ = a.folderTarget(ctx, t, p, action.Target)
				require(folderNode.generation == action.Fingerprint, 409, "FOLDER_GRANT_CHANGED: 设备已重新连接，请重新申请")
			case "trigger_update":
				n, _ := a.updateTarget(ctx, t, p, action.Target)
				if action.Fingerprint != n.generation {
					stale = true
					break
				}
				setUpdateStatus(ctx, t, p.UserID, action.Target, n, "checking")
				update = n
				result = localized(userLanguage(ctx, t, p.UserID), "已请求设备空闲时更新并重启派派协作。", "Requested a PaiCo update and restart when idle.")
			case "disable_device_agent":
				if !exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND id=$4", p.UserID, action.Node, action.Engine, action.Target) {
					stale = true
					break
				}
				key, enabled := a.deviceDisableTarget(ctx, t, p, action.Node, action.Engine)
				if key != action.Fingerprint {
					stale = true
					break
				}
				if enabled {
					changed(ctx, t, "UPDATE node_agents SET enabled=false,ready=false,quota=NULL WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, action.Node, key)
					exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=NULL,default_worker_model=NULL WHERE user_id=$1 AND id=$2 AND default_worker_engine=$3", p.UserID, action.Node, action.Engine)
				}
			default:
				fail(409, "unknown pending workspace action")
			}
			if stale {
				cardStatus = "expired"
				result = localized(userLanguage(ctx, t, p.UserID), "配置或受影响派派已变化，原确认已失效，请重新提出。", "Settings or affected Pais changed. Submit a new request.")
			}
		} else if action.Action == folderGrantAction {
			cardStatus = "denied"
			result = localized(userLanguage(ctx, t, p.UserID), "已拒绝工作文件夹授权。", "Working folder access declined.")
		}
		activity := i.str("activity_id")
		settleDecision(ctx, t, p.UserID, session, activity, cardStatus, nil)
		if folderNode != nil {
			// Commit before sending. If Core exits, the delayed receipt reports
			// an unconfirmed outcome without retrying the device mutation.
			changed(ctx, t, `UPDATE task_cards SET available_at=clock_timestamp()+interval '30 seconds'
    WHERE user_id=$1 AND reply_to_card_id=$2 AND status='pending'`, p.UserID, activity)
			return
		}
		workspaceResult(ctx, t, p.UserID, session, result)
	})
	if folderNode != nil {
		result, stale = a.applyFolderGrant(context.WithoutCancel(ctx), p, session, i.str("activity_id"), action, folderNode)
		if stale {
			cardStatus = "failed"
		}
	}
	if update != nil {
		sendUpdate(update)
	}
	a.finishSkillUpdate(p.UserID, action.Target, retired, cleanup)
	if choice == "confirm" && !stale && action.Action == "delete_skill" {
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
	}
	a.collaborationDispatcher().signal()
	a.foregroundDispatcher().signal()
	status := 200
	if stale {
		status = 409
	}
	jsonOut(w, status, map[string]any{"session_id": session, "proposal_id": proposalID, "status": cardStatus, "text": result})
}
