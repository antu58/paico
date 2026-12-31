package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func (a *app) checkPaiText(ctx context.Context, t *sql.Tx, user, token string, texts ...string) {
	mask := a.sourceMask(ctx, t, user)
	for _, s := range texts {
		argument(a.safeMemoryContent(s) && a.connectorText(s, token) == s && mask.text(s) == s && !strings.Contains(s, "<!-- skiff:"),
			400, "unsafe_profile", "Remove credentials, private paths and platform markers from the profile.")
	}
}

// The host tool delivers a durable card, never a live approval waiter.
func (a *app) proposePai(ctx context.Context, x *hostTurn, v protocol.ToolCallPayload) protocol.ToolResultPayload {
	c := x.call
	p := c.Actor
	action, kind := "pais.create", "pai-create"
	if v.Tool == "delete_pai" {
		action, kind = "pais.delete", "pai-delete"
	}
	ctx, _, i := a.authorizeAction(ctx, c, input{"action": jsonString(action), "input": v.Args})
	node := ""
	if kind == "pai-create" {
		node = x.n.host.node
		if i["host_node_id"] != nil {
			node = resolveDeviceTarget(ctx, a.db, p, required(i.str("host_node_id")), true)
		}
		i["host_node_id"] = jsonString(node)
	}
	activity := id()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		source, body := c.directInput(ctx, t)
		require(c.pass().direct && source != "" && source == c.SourceMessageID && x.publicSource(ctx, t), 403, "owner workbench input required")
		recheckWorkspaceTurn(ctx, t)
		if kind == "pai-create" {
			for k := range i {
				if k != "host_node_id" {
					s := i.str(k)
					argument(s != "" && strings.Contains(body, s), 400, "profile_source_denied", "Use exact profile excerpts from the current owner message.")
					i[k] = jsonString(s)
				}
			}
			name := i.str("name")
			argument(protocol.ValidPaiProfile(body, name, i.str("summary"), i.str("persona")), 400, argInvalidField, "Provide a name and duties or a role within the current request.")
		}
		receipt := toolIntent(withToolIntent(ctx, c, v.Tool, digest(kind+":"+source), i))
		require(receipt.lookup(ctx, t) == "", 409, "proposal already delivered")
		lang := userLanguage(ctx, t, p.UserID)
		var card map[string]any
		var title string
		if kind == "pai-delete" {
			card = a.deletePaiCard(ctx, t, x, body, i, lang)
			title = localized(lang, "删除派派 · ", "Delete Pai · ") + card["title"].(string)
		} else {
			name := i.str("name")
			if _, code := a.prepareTarget(ctx, t, p, node); code != "" {
				panic(hostError{code, node, false})
			}

			if i.str("summary") == name && i.str("persona") == name {
				i["summary"] = jsonString(localized(lang, "担任「"+name+"」，负责需求分析、执行与结果核对。", "Responsible for "+name+"."))
				i["persona"] = jsonString(localized(lang, "我的岗位是「"+name+"」。我会分析需求、完成职责范围内的工作并核对结果，说明不确定之处和需要主人决定的问题。", "I am "+name+". I analyze requirements, carry out work within my role, verify results and flag uncertainties and decisions for the owner."))
			}
			argument(len(i.raw("persona")) <= protocol.MaxPersonaBytes, 400, argInvalidLength, "Persona exceeds its byte limit.")
			i["role_type"] = jsonString(i.def("role_type", inferRole(name+" "+i.str("persona"))))
			i["avatar"] = jsonString(a.memberAvatar(ctx, t, p.UserID, i.str("avatar")))
			a.checkPaiText(ctx, t, p.UserID, digest(x.frame.RequestID), name, i.str("summary"), i.str("persona"), i.str("role_type"), i.str("avatar"))
			var device string
			var identity []byte
			must(t.QueryRowContext(ctx, `SELECT coalesce(nullif(n.alias,''),n.name),jsonb_build_array(n.created_at,n.host_configured_at) FROM agent_nodes n WHERE user_id=$1 AND id=$2 AND owner_subject=$3 FOR SHARE`, p.UserID, node, p.Subject).Scan(&device, &identity))
			i["device_identity"] = identity
			card = map[string]any{"title": name, "description": i.str("summary"), "device": device, "target_id": node, "role_type": i.str("role_type"), "avatar": i.str("avatar")}
			title = localized(lang, "创建派派 · ", "Create Pai · ") + name
		}
		i["source_id"] = jsonString(source)
		i["bot_id"] = jsonString(c.Bot)
		card["kind"], card["expires_at"] = kind, time.Now().UTC().Add(24*time.Hour)
		task := a.decisionTask(ctx, t, c, title, card)
		a.sealCardStream(t, p.UserID, c.Session, c.Turn)
		insertDecision(ctx, t, p.UserID, c.Session, c.Turn, task, activity, title, card, i, nil)
		receipt.save(ctx, t, activity)
		changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE session_id=$1 AND id=$2`, c.Session, source)
		changed(ctx, t, `UPDATE bot_sessions SET last_message_preview=$2,last_message_at=clock_timestamp(),unread_count=unread_count+1 WHERE id=$1`, c.Session, title)
		// The successful action is represented by its own card, not a canceled tail step.
		mid := digest("tools:" + c.Session + ":" + c.Turn)[:32]
		step := digest(mid + ":" + v.Tool + ":" + v.OperationID)[:32]
		exec(ctx, t, `DELETE FROM session_messages WHERE id=$1 AND role='system' AND queue_input#>>'{tool_steps,-1,id}'=$2 AND jsonb_array_length(queue_input->'tool_steps')=1`, mid, step)
		exec(ctx, t, `UPDATE session_messages SET queue_input=queue_input #- '{tool_steps,-1}' WHERE id=$1 AND role='system' AND queue_input#>>'{tool_steps,-1,id}'=$2`, mid, step)
		ok, _ := a.finishPlainChatMessageTx(ctx, t, p, c.Session, c.Turn, "", chatModelReply{}, true)
		require(ok, 409, "turn expired")
	})
	return protocol.ToolResultPayload{OK: true, Result: mustJSON(map[string]string{"status": "pending_confirmation", "activity_id": activity}), Committed: &protocol.TurnCommittedPayload{Status: "succeeded", MessageID: activity, MemoryWrite: slices.Contains(x.grant, "remember_fact")}}
}

// A reconnect can retry the same device. Replacement, withdrawal, a new task
// generation or loss of the original owner input invalidates the decision.
const validPaiProposal = `d.expires_at>clock_timestamp() AND EXISTS(
 SELECT FROM bot_sessions s JOIN users u ON u.id=s.user_id
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(s.user_id,d.task_id,d.task_epoch)
 JOIN session_messages origin ON (origin.session_id,origin.id,origin.turn_id)=(s.id,d.payload_json#>>'{proposal,source_id}',d.turn_id)
 WHERE (s.user_id,s.id)=(d.user_id,d.session_id) AND s.bot_id=d.payload_json#>>'{proposal,bot_id}'
 AND u.deleted_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND s.deleting_at IS NULL AND s.closed_at IS NULL
 AND i.bot_id=s.bot_id AND i.session_id=s.id AND i.status IN ` + taskActive + `
 AND ` + ownerHistorySource + ` AND ` + workbenchSession + `
 AND CASE WHEN d.kind='pai-delete' THEN
   d.target_id<>s.bot_id AND EXISTS(SELECT FROM bots target JOIN agent_nodes n ON (n.user_id,n.id)=(target.user_id,target.host_node_id)
    WHERE (target.user_id,target.id,n.owner_subject)=(s.user_id,d.target_id,u.subject)
    AND target.deleted_at IS NULL AND target.deleting_at IS NULL
    AND ` + deletePaiIdentity + `=d.payload_json#>'{proposal,target_identity}')
 ELSE EXISTS(SELECT FROM agent_nodes n WHERE (n.user_id,n.id,n.owner_subject)=(s.user_id,d.target_id,u.subject)
 AND jsonb_build_array(n.created_at,n.host_configured_at)=d.payload_json#>'{proposal,device_identity}') END)`

func (a *app) decidePai(w http.ResponseWriter, r *http.Request) {
	a.decidePaiProposal(w, r, "pai-create")
}

func (a *app) decidePaiDelete(w http.ResponseWriter, r *http.Request) {
	a.decidePaiProposal(w, r, "pai-delete")
}

func (a *app) decidePaiProposal(w http.ResponseWriter, r *http.Request, kind string) {
	a.requireOwner(r)
	ctx, p, session := r.Context(), who(r), safeID(r.PathValue("id"))
	i := readInput(w, r)
	scheduleFields(i, "task_id", "activity_id", "expected_revision", "decision")
	task, activity, choice := safeID(i.str("task_id")), safeID(i.str("activity_id")), i.str("decision")
	require(kind == "pai-create" && choice == "preview" || choice == "confirm" || choice == "cancel", 400, "invalid decision")
	require(i.integer("expected_revision") == 1, 409, "decision version changed")
	w.Header().Set("Cache-Control", "no-store")
	var targetID, key, code string
	var target *nodeConn
	var response any
	var created, missing bool
	// Re-read the immutable proposal under the account lock before each effect.
	check := func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.requireWritableChat(ctx, t, p, session)
		var status, result string
		var raw []byte
		var valid bool
		err := t.QueryRowContext(ctx, `SELECT status,coalesce(result_ref,revocation_reason,''),target_id,payload_json->'proposal',`+validPaiProposal+`
 FROM decisions d WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3 AND d.task_id=$4 AND kind=$5
 AND revision=CASE WHEN status='pending' THEN 1 ELSE 2 END FOR UPDATE`, p.UserID, session, activity, task, kind).Scan(&status, &result, &targetID, &raw, &valid)
		require(err != sql.ErrNoRows, 409, "decision no longer active")
		must(err)
		if kind == "pai-delete" && status == "expired" && result == "missing" {
			missing = true
			targetID = ""
			return
		}
		if status == "pending" {
			if !valid {
				settleDecision(ctx, t, p.UserID, session, activity, "expired", nil)
				missing = kind == "pai-delete" && !a.botAccess(ctx, t, p, targetID)
				targetID = ""
				return
			}
			var proposal input
			must(json.Unmarshal(raw, &proposal))
			switch choice {
			case "preview":
				response = map[string]string{"persona": proposal.raw("persona")}
				return
			case "cancel":
				settleDecision(ctx, t, p.UserID, session, activity, "canceled", nil)
				response = map[string]bool{"canceled": true}
				return
			}
			if key == "" {
				return
			}
			if kind == "pai-delete" {
				require(targetID == key, 409, "decision target changed")
				settleDecision(ctx, t, p.UserID, session, activity, "confirmed", nil)
				response = map[string]bool{"deleted": true}
				return
			}
			if code != "" {
				panic(hostError{code, targetID, false})
			}
			current, reason := a.prepareTarget(ctx, t, p, targetID)
			if reason != "" {
				panic(hostError{reason, targetID, false})
			}
			require(current == target && !target.paused.Load(), 409, "host changed")
			a.checkPaiText(ctx, t, p.UserID, "", proposal.str("name"), proposal.str("summary"), proposal.raw("persona"), proposal.str("role_type"), proposal.str("avatar"))
			a.insertBot(ctx, t, p, key, proposal, targetID)
			changed(ctx, t, "UPDATE decisions SET result_ref=$3 WHERE user_id=$1 AND id=$2 AND status='pending'", p.UserID, activity, key)
			settleDecision(ctx, t, p.UserID, session, activity, "confirmed", nil)
			result, status, created = key, "accepted", true
		}
		if choice == "cancel" && status == "revoked" && (kind == "pai-create" || result == "canceled") {
			response = map[string]bool{"canceled": true}
			return
		}
		require(choice == "confirm" && status == "accepted", 409, "decision no longer active")
		if kind == "pai-delete" {
			response = map[string]bool{"deleted": true}
			return
		}
		require(result != "", 409, "decision no longer active")
		response = one(ctx, t, "SELECT id,name,summary FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", p.UserID, result)
	}
	tx(ctx, a.db, check)
	if response == nil && targetID != "" && kind == "pai-delete" {
		a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
			tx(ctx, conn, check)
			if response != nil || targetID == "" {
				return
			}
			key = targetID
			a.deleteMemberLocked(ctx, conn, p, key, nil, func(t *sql.Tx) {
				check(t)
				require(response != nil, 409, "decision no longer active")
			})
		})
		if key != "" {
			a.memberDeleted(p, key)
		}
	} else if response == nil && targetID != "" {
		key = id()
		target, code = a.preparePai(ctx, p, targetID, key)
		tx(ctx, a.db, check)
	}
	require(!missing, 409, "PAI_NOT_FOUND: target Pai not found")
	require(response != nil, 409, "decision no longer active")
	if created {
		a.syncHost(ctx, target)
	}
	jsonOut(w, 200, response)
}

func (a *app) expirePaiProposals(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("Pai proposal expiry deferred")
		}
	}()
	var stale []struct{ User, Session, ID string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT user_id AS user,session_id AS session,id FROM decisions d WHERE kind IN ('pai-create','pai-delete') AND status='pending' AND NOT (`+validPaiProposal+`) LIMIT 100`), &stale))
	for _, d := range stale {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, d.User)
			if exists(ctx, t, "SELECT FROM decisions d WHERE user_id=$1 AND id=$2 AND status='pending' AND NOT ("+validPaiProposal+") FOR UPDATE", d.User, d.ID) {
				settleDecision(ctx, t, d.User, d.Session, d.ID, "expired", nil)
			}
		})
	}
}
