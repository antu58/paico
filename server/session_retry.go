package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

func chatDrafts(ctx context.Context, q querier, p actor, key string) json.RawMessage {
	var drafts []byte
	must(q.QueryRowContext(ctx, `SELECT `+sessionDraftAttachments+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key).Scan(&drafts))
	return json.RawMessage(drafts)
}

// A retry starts a new fenced attempt on the existing user message. No
// attachment record or remote object is created. Repeat requests after a
// successful attempt return the original reply instead of invoking the CLI again.
func (a *app) retryChatSession(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	messageID := safeID(readInput(w, r).str("message_id"))
	turn := id()
	var bot, message, name, persona, prompt, replyID, reply, thinking string
	var images []chatImage
	var target cloudChatTarget
	var externalID string
	var source, localFiles []byte
	metadata := make([]attachmentMetadata, 0)
	a.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		bot = a.chatSessionBot(ctx, t, p, key)
		var messageStatus string
		var oldTurn sql.NullString
		var expectedAttachments int
		var webhookOrigin, collaborationOrigin bool
		state := lockCloudChatSession(ctx, t, p, key)
		must(t.QueryRowContext(ctx, `SELECT content,status,turn_id,attachment_count,webhook_origin,queue_input->'source',queue_input->'local_files',NOT (`+foregroundOwned+`) FROM session_messages m WHERE session_id=$1 AND id=$2 AND role='user' FOR UPDATE`, key, messageID).Scan(&message, &messageStatus, &oldTurn, &expectedAttachments, &webhookOrigin, &source, &localFiles, &collaborationOrigin))
		require(!exists(ctx, t, "SELECT 1 FROM bot_collaboration_turns WHERE user_id=$1 AND session_id=$2 AND id=$3", p.UserID, key, messageID), 409, "回执正在排队重试")
		require(!webhookOrigin, 409, "入站 Webhook 请从接入入口测试或由外部系统重发；如需执行任务，请在会话中明确提出")
		rows, err := t.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM session_attachments WHERE user_id=$1 AND session_id=$2 AND bot_id=$3 AND message_id=$4 ORDER BY created_at,id`, p.UserID, key, bot, messageID)
		must(err)
		var selected []chatAttachment
		func() {
			defer rows.Close()
			for rows.Next() {
				meta, e := scanAttachment(rows)
				must(e)
				require(!meta.Deleting, 409, "附件正在删除，请完成会话删除")
				selected = append(selected, meta)
				metadata = append(metadata, meta.attachmentMetadata)
			}
			must(rows.Err())
		}()
		require(oldTurn.Valid, 409, "该消息不是可重试的对话请求")
		require(len(selected) == expectedAttachments, 409, "原附件正在删除，请完成会话删除")
		if messageStatus == "sent" {
			must(t.QueryRowContext(ctx, `SELECT id,content,thinking FROM session_messages WHERE session_id=$1 AND reply_to_message_id=$2 AND role='assistant'`, key, messageID).Scan(&replyID, &reply, &thinking))
			return
		}
		require(!collaborationOrigin, 409, "请通过原协作单重新发送")
		require(!exists(ctx, t, `SELECT 1 FROM connector_inbox WHERE session_id=$1 AND turn_id=$2`, key, oldTurn.String), 409, "请在原连接器对话重新发送消息")
		require(messageStatus == "failed" && !state.ActiveTurn, 409, "当前回复仍在处理中")
		target, err = a.resolveCloudChatTarget(ctx, t, p.UserID, key, backgroundSystemSource(source))
		must(err)
		externalID = target.ExternalSessionID
		must(t.QueryRowContext(ctx, `SELECT name,persona FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL`, p.UserID, bot).Scan(&name, &persona))
		prompt, images, metadata = a.materializeChatAttachments(ctx, message, selected)
		if localFiles != nil {
			prompt = appendLocalFilesPrompt(prompt, parseLocalFiles(input{"local_files": localFiles}))
		}
		changed(ctx, t, `UPDATE bot_sessions SET status='running',chat_engine=COALESCE(chat_engine,$5),active_turn_id=$4,active_turn_expires_at=clock_timestamp()+interval '90 seconds',updated_at=now() WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id IS NULL`, p.UserID, p.Subject, key, turn, target.Engine)
		changed(ctx, t, `UPDATE session_messages SET status='sending',turn_id=$2,error='' WHERE id=$1 AND session_id=$3 AND status='failed'`, messageID, turn, key)
	})
	if replyID != "" {
		a.writeChatModelReply(w, ctx, p, key, messageID, replyID, reply, thinking, metadata)
		return
	}
	defer a.renewForegroundTurn(p.UserID, key, turn)()
	prompt = a.forwardedTaskPrompt(ctx, p.UserID, bot, key, prompt, source)
	a.runPlainChatModel(w, ctx, p, bot, key, turn, messageID, name, persona, prompt, target, externalID, images, metadata)
}

// A proposal is a committed business fact even if the model reply fails
// or the process restarts. Preserve its original confirmation ID and render
// it exactly once, so the user can resolve or cancel it before retrying.
func persistPendingRelationCard(ctx context.Context, q querier, session string, pending sql.NullString) bool {
	if !pending.Valid {
		return false
	}
	var proposal projectRelationProposal
	must(json.Unmarshal([]byte(pending.String), &proposal))
	if hasPendingRelationCard(ctx, q, session, proposal.ProposalID) {
		return false
	}
	b, err := json.Marshal(proposal.card())
	must(err)
	exec(ctx, q, `INSERT INTO session_messages(id,session_id,role,content,question_card,created_at) VALUES($1,$2,'assistant','请确认以下项目关系。',$3,clock_timestamp())`, id(), session, string(b))
	return true
}

func hasPendingRelationCard(ctx context.Context, q querier, session, proposal string) bool {
	return exists(ctx, q, `SELECT 1 FROM session_messages WHERE session_id=$1 AND question_card->'relation'->>'proposal_id'=$2 AND card_status IS NULL`, session, proposal)
}
func (a *app) recoverPendingRelationCards(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		rows, err := t.QueryContext(ctx, `SELECT id,project_relation_state::text FROM bot_sessions WHERE project_relation_state IS NOT NULL`)
		must(err)
		type card struct {
			session string
			pending sql.NullString
		}
		var cards []card
		func() {
			defer rows.Close()
			for rows.Next() {
				var c card
				must(rows.Scan(&c.session, &c.pending))
				cards = append(cards, c)
			}
			must(rows.Err())
		}()
		for _, c := range cards {
			if persistPendingRelationCard(ctx, t, c.session, c.pending) {
				exec(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview='请确认以下项目关系。',updated_at=now() WHERE id=$1`, c.session)
			}
		}
	})
}
