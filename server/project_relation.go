package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type projectRelationProposal struct {
	ProposalID              string `json:"proposal_id"`
	Action                  string `json:"action"`
	Code                    string `json:"code,omitempty"`
	ExistingName            string `json:"existing_name,omitempty"`
	Name                    string `json:"name,omitempty"`
	Description             string `json:"description,omitempty"`
	ContextNote             string `json:"context_note,omitempty"`
	RememberSkippedLocation bool   `json:"remember_skipped_location,omitempty"`
	RelationDescription     string `json:"relation_description"`
}

func (p projectRelationProposal) card() questionCard {
	options := []questionOption{}
	if p.Action == "link_existing" {
		options = append(options, questionOption{ID: "link_existing", Label: "加入已有项目 [" + p.Code + "] " + p.ExistingName})
	}
	if p.Action != "unlink" {
		options = append(options, questionOption{ID: "create_and_link", Label: "新建并加入"})
	} else {
		options = append(options, questionOption{ID: "unlink", Label: "确认退出项目 [" + p.Code + "] " + p.ExistingName})
	}
	options = append(options, questionOption{ID: "skip", Label: "暂不加入"})
	if p.Action == "unlink" {
		options[len(options)-1].Label = "取消"
	}
	return questionCard{Kind: "project-relation", Title: "确认加入或退出项目", Name: firstConfigured(p.ExistingName, p.Name), Description: p.RelationDescription, Fields: []questionField{{ID: "choice", Label: "确认项目参与", Mode: "single", Options: options}}, Relation: &p}
}

func resolveProjectCode(ctx context.Context, q querier, user, code string) (key, name string, group bool) {
	group = strings.HasPrefix(code, "PG-")
	table := "projects"
	if group {
		table = "project_groups"
	}
	if err := q.QueryRowContext(ctx, "SELECT id,name FROM "+table+" WHERE user_id=$1 AND code=$2", user, code).Scan(&key, &name); err != nil {
		if err == sql.ErrNoRows {
			fail(404, "project not found")
		}
		must(err)
	}
	return
}

func (a *app) proposeProjectRelation(ctx context.Context, call callContext, i input) questionCard {
	require(call.Permission == "plain_chat" && call.Session != "" && call.Turn != "" && a.owner(ctx, a.db, call.Actor), 403, "项目关系确认需要个人工作台的当前会话；外部连接器无法代替用户确认")
	for k := range i {
		require(k != "bot_id" && k != "current_bot_id" && k != "member_relations", 403, "只能修改自己的项目关系")
		require(k == "action" || k == "code" || k == "name" || k == "description" || k == "relation_description" || k == "context_note" || k == "remember_skipped_location", 400, "unsupported proposal field")
	}
	p := projectRelationProposal{ProposalID: id(), Action: i.str("action"), Code: strings.ToUpper(i.str("code")), Name: i.str("name"), Description: i.raw("description"), ContextNote: i.raw("context_note"), RelationDescription: relationDescription(i.raw("relation_description"))}
	p.RememberSkippedLocation = i.yes("remember_skipped_location")
	require(p.Action == "link_existing" || p.Action == "create_and_link" || p.Action == "unlink", 400, "invalid relation action")
	require(len([]rune(p.Name)) <= 80 && len(p.Description) <= 32<<10 && len(p.ContextNote) <= 1<<20, 400, "invalid proposed project")
	if p.RememberSkippedLocation {
		require(p.Action != "unlink" && !strings.HasPrefix(p.Code, "PG-") && strings.TrimSpace(p.ContextNote) != "" && len(p.ContextNote) <= 4<<10, 400, "invalid discovered location")
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		require(a.botAccess(ctx, t, call.Actor, call.Bot), 403, "Pai access denied")
		if p.Action != "create_and_link" {
			require(p.Code != "", 400, "project code required")
			key, name, group := resolveProjectCode(ctx, t, call.Actor.UserID, p.Code)
			p.ExistingName = name
			if p.Name == "" {
				p.Name = name
			}
			if p.Action == "unlink" {
				table, column := "project_bots", "project_id"
				if group {
					table, column = "project_group_bots", "group_id"
				}
				require(exists(ctx, t, "SELECT 1 FROM "+table+" WHERE user_id=$1 AND "+column+"=$2 AND bot_id=$3", call.Actor.UserID, key, call.Bot), 400, "Pai has no direct relationship")
			}
		} else {
			require(p.Name != "", 400, "new project name required")
			p.Code = ""
		}
		encoded, err := json.Marshal(p)
		must(err)
		res, err := t.ExecContext(ctx, "UPDATE bot_sessions SET project_relation_state=$5,updated_at=now() WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND active_turn_id=$4 AND status='running' AND project_relation_state IS NULL AND workspace_action_state IS NULL AND close_after_turn_id IS NULL", call.Actor.UserID, call.Session, call.Bot, call.Turn, string(encoded))
		must(err)
		n, err := res.RowsAffected()
		must(err)
		require(n == 1, 409, "relation proposal already pending or conversation ended")
	})
	return p.card()
}

// The account lock serializes this read/merge with normal project edits.
// Preserve the existing Markdown and avoid duplicate location paragraphs.
func appendProjectContextNote(ctx context.Context, t *sql.Tx, user, project, proposed string) {
	note := strings.TrimSpace(proposed)
	if note == "" {
		return
	}
	var current string
	must(t.QueryRowContext(ctx, "SELECT context_note FROM projects WHERE user_id=$1 AND id=$2", user, project).Scan(&current))
	if strings.Contains(strings.TrimSpace(current), note) {
		return
	}
	merged := proposed
	if strings.TrimSpace(current) != "" {
		merged = strings.TrimRight(current, "\r\n") + "\n\n" + note
	}
	require(len(merged) <= 1<<20, 400, "shared context too long")
	exec(ctx, t, "UPDATE projects SET context_note=$3 WHERE user_id=$1 AND id=$2", user, project, merged)
}

// A skipped discovery is a personal preference, not a project fact. The
// managed runtime memory is read-only, so persist it at the confirmation
// boundary rather than relying on a subsequent model turn to write memory.
func (a *app) rememberSkippedProjectLocation(ctx context.Context, t *sql.Tx, user, bot, note string) {
	path := filepath.Join(a.root, user, "bots", bot, "MEMORY.md")
	defer a.fileLocks.lock(user)()
	old, err := os.ReadFile(path)
	must(err)
	entry := " 暂不关联的项目位置：" + memoryQuoted(strings.TrimSpace(note))
	for _, line := range strings.Split(string(old), "\n") {
		if strings.HasSuffix(line, entry) {
			return
		}
	}
	content := string(old)
	if !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	content += "\n- " + time.Now().UTC().Format("2006-01-02") + entry + "\n"
	a.checkQuota(ctx, t, user, int64(len(content)-len(old)))
	must(replaceMemoryFile(path, []byte(content)))
	onTransactionRollback(t, func() {
		defer a.fileLocks.lock(user)()
		if err := replaceMemoryFile(path, old); err != nil {
			log.Print("skipped project location memory restore failed")
		}
	})
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('bot.updated',$1,'bot',$2,'{}')`, user, bot)
}

func (a *app) answerProjectRelation(w http.ResponseWriter, r *http.Request) {
	p, ctx, session := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
	proposalID, choice := safeID(i.str("proposal_id")), i.str("choice")
	if cancelConfirmation(i) {
		choice = "skip"
	}
	defer a.quotaWriteLock(ctx, p.UserID)()
	var stale bool
	var resultID, resultCode, resultText string
	group := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		bot := a.chatSessionBot(ctx, t, p, session)
		var raw sql.NullString
		var active bool
		var needs bool
		must(t.QueryRowContext(ctx, "SELECT project_relation_state::text,active_turn_id IS NOT NULL,needs_you FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE", p.UserID, session).Scan(&raw, &active, &needs))
		require(!active && needs && raw.Valid, 409, "no pending project relation")
		var proposal projectRelationProposal
		must(json.Unmarshal([]byte(raw.String), &proposal))
		checkDecision(ctx, t, session, "project-relation", proposalID, i)
		require(proposal.ProposalID == proposalID, 409, "project relation proposal changed")
		allowed := false
		for _, opt := range proposal.card().Fields[0].Options {
			if opt.ID == choice {
				allowed = true
			}
		}
		require(allowed, 400, "invalid relation choice")
		if choice != "skip" && proposal.Code != "" {
			table := "projects"
			if strings.HasPrefix(proposal.Code, "PG-") {
				table = "project_groups"
			}
			if !exists(ctx, t, "SELECT 1 FROM "+table+" WHERE user_id=$1 AND code=$2", p.UserID, proposal.Code) {
				stale = true
				resultText = "原项目已删除，此次项目确认已失效。"
				changed(ctx, t, "UPDATE bot_sessions SET project_relation_state=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, resultText)
				markSessionCards(ctx, t, session, "project-relation", "expired")
				refreshSessionNeedsYou(ctx, t, p.UserID, session)
				exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, resultText)
				return
			}
		}
		switch choice {
		case "skip":
			if proposal.RememberSkippedLocation {
				a.rememberSkippedProjectLocation(ctx, t, p.UserID, bot, proposal.ContextNote)
			}
			resultText = "已取消此次项目调整。"
		case "create_and_link":
			resultID = id()
			a.insertProject(ctx, t, p, resultID, bootstrapData{Name: proposal.Name, Description: proposal.Description, ContextNote: proposal.ContextNote, MemberRelations: []memberRelation{{BotID: bot, RelationDescription: proposal.RelationDescription}}})
			must(t.QueryRowContext(ctx, "SELECT code FROM projects WHERE user_id=$1 AND id=$2", p.UserID, resultID).Scan(&resultCode))
			resultText = "已创建并加入 [" + resultCode + "] " + proposal.Name + "。"
		case "link_existing", "unlink":
			var name string
			resultID, name, group = resolveProjectCode(ctx, t, p.UserID, proposal.Code)
			resultCode = proposal.Code
			if choice == "link_existing" {
				if !group {
					appendProjectContextNote(ctx, t, p.UserID, resultID, proposal.ContextNote)
				}
				a.changeProjectMembers(ctx, t, p, resultID, group, input{"member_relations": relationPayload([]memberRelation{{BotID: bot, RelationDescription: proposal.RelationDescription}})})
				resultText = "已加入 [" + resultCode + "] " + name + "。"
			} else {
				b, err := json.Marshal([]string{bot})
				must(err)
				a.changeProjectMembers(ctx, t, p, resultID, group, input{"unlink_bot_ids": b})
				resultText = "已退出 [" + resultCode + "] " + name + "。"
			}
			a.syncProjectMemory(ctx, t, p.UserID, "")
		}
		var label string
		for _, opt := range proposal.card().Fields[0].Options {
			if opt.ID == choice {
				label = opt.Label
			}
		}
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'user',$3,clock_timestamp())", id(), session, label)
		var projectID, groupID any
		if resultID != "" {
			if group {
				groupID = resultID
			} else {
				projectID = resultID
			}
		}
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_project_id,created_group_id,created_at) VALUES($1,$2,'assistant',$3,$4,$5,clock_timestamp())", id(), session, resultText, projectID, groupID)
		changed(ctx, t, "UPDATE bot_sessions SET project_relation_state=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, resultText)
		cardStatus := "confirmed"
		if choice == "skip" {
			cardStatus = "canceled"
		}
		markSessionCards(ctx, t, session, "project-relation", cardStatus)
		refreshSessionNeedsYou(ctx, t, p.UserID, session)
	})
	if stale {
		jsonOut(w, 409, map[string]any{"code": "PROJECT_RELATION_EXPIRED", "error": resultText, "session_id": session})
		return
	}
	jsonOut(w, 200, map[string]any{"session_id": session, "code": resultCode, "entity_id": resultID, "text": resultText})
}
