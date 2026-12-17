package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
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

func (p projectRelationProposal) card() questionCard { return p.localizedCard("") }
func (p projectRelationProposal) localizedCard(lang string) questionCard {
	options := []questionOption{}
	if p.Action == "link_existing" {
		options = append(options, questionOption{ID: "link_existing", Label: localized(lang, "加入已有项目 [", "Join existing project [") + p.Code + "] " + p.ExistingName})
	}
	if p.Action != "unlink" {
		options = append(options, questionOption{ID: "create_and_link", Label: localized(lang, "新建并加入", "Create and join")})
	} else {
		options = append(options, questionOption{ID: "unlink", Label: localized(lang, "确认退出项目 [", "Leave project [") + p.Code + "] " + p.ExistingName})
	}
	options = append(options, questionOption{ID: "skip", Label: localized(lang, "暂不加入", "Not now")})
	if p.Action == "unlink" {
		options[len(options)-1].Label = localized(lang, "取消", "Cancel")
	}
	return questionCard{Kind: "project-relation", Title: localized(lang, "确认加入或退出项目", "Confirm project membership"), Name: firstConfigured(p.ExistingName, p.Name), Description: p.RelationDescription, Fields: []questionField{{ID: "choice", Label: localized(lang, "确认项目参与", "Project membership"), Mode: "single", Options: options}}, Relation: &p}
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
	for _, text := range []string{p.Name, p.Description, p.ContextNote, p.RelationDescription} {
		a.safeMemoryText(text, "")
	}
	p.RememberSkippedLocation = i.yes("remember_skipped_location")
	require(p.Action == "link_existing" || p.Action == "create_and_link" || p.Action == "unlink", 400, "invalid relation action")
	require(len([]rune(p.Name)) <= 80 && len(p.Description) <= 32<<10 && len(p.ContextNote) <= 1<<20, 400, "invalid proposed project")
	if p.RememberSkippedLocation {
		require(p.Action != "unlink" && !strings.HasPrefix(p.Code, "PG-") && strings.TrimSpace(p.ContextNote) != "" && len(p.ContextNote) <= 4<<10, 400, "invalid discovered location")
	}
	var result questionCard
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		lang := userLanguage(ctx, t, call.Actor.UserID)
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
		workspaceSessionTurn(ctx, t, call)
		content := localized(lang, "请确认以下项目关系。", "Confirm the project membership below.")
		changed(ctx, t, `UPDATE bot_sessions SET updated_at=now(),last_message_at=now(),last_message_preview=$5,has_unread=true,unread_count=unread_count+1
		 WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND active_turn_id=$4 AND status='running' AND close_after_turn_id IS NULL`, call.Actor.UserID, call.Session, call.Bot, call.Turn, content)
		var card map[string]any
		result = p.localizedCard(lang)
		result.Description = a.collaborationSummary(result.Description, 1200)
		must(json.Unmarshal(mustJSON(result), &card))
		result.TaskID = a.decisionTask(ctx, t, call, result.Title, card)
		result.ActivityID = id()
		insertDecision(ctx, t, call.Actor.UserID, call.Session, call.Turn, result.TaskID, result.ActivityID, content, card, p, nil)
	})
	return result
}

// The account lock serializes this read/merge with normal project edits.
// Preserve the existing Markdown and avoid duplicate location paragraphs.
func (a *app) appendProjectContextNote(ctx context.Context, t *sql.Tx, user, project, proposed string) {
	note := strings.TrimSpace(proposed)
	if note == "" {
		return
	}
	a.safeMemoryText(proposed, "")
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

func (a *app) answerProjectRelation(w http.ResponseWriter, r *http.Request) {
	p, ctx, session := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
	proposalID, choice := safeID(i.str("proposal_id")), i.str("choice")
	if cancelConfirmation(i) {
		choice = "skip"
	}
	// Declining a proposed link may explicitly save its location as a personal note.
	if choice == "skip" {
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	var stale bool
	var resultID, resultCode, resultText string
	group := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		lang := userLanguage(ctx, t, p.UserID)
		bot := a.chatSessionBot(ctx, t, p, session)
		var proposal projectRelationProposal
		lockProposal(ctx, t, p.UserID, session, "project-relation", i, &proposal)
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
				resultText = localized(lang, "原项目已删除，此次项目确认已失效。", "The project was deleted. This confirmation has expired.")
				changed(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, resultText)
				settleDecision(ctx, t, p.UserID, session, i.str("activity_id"), "expired")
				exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, resultText)
				return
			}
		}
		switch choice {
		case "skip":
			if proposal.RememberSkippedLocation {
				a.rememberSkippedProjectLocation(ctx, t, p.UserID, bot, session, proposal.ContextNote)
			}
			resultText = localized(lang, "已取消此次项目调整。", "Project change canceled.")
		case "create_and_link":
			resultID = id()
			a.insertProject(ctx, t, p, resultID, bootstrapData{Name: proposal.Name, Description: proposal.Description, ContextNote: proposal.ContextNote, MemberRelations: []memberRelation{{BotID: bot, RelationDescription: proposal.RelationDescription}}})
			must(t.QueryRowContext(ctx, "SELECT code FROM projects WHERE user_id=$1 AND id=$2", p.UserID, resultID).Scan(&resultCode))
			resultText = localized(lang, "已创建并加入 ["+resultCode+"] "+proposal.Name+"。", "Created and joined ["+resultCode+"] "+proposal.Name+".")
		case "link_existing", "unlink":
			var name string
			resultID, name, group = resolveProjectCode(ctx, t, p.UserID, proposal.Code)
			resultCode = proposal.Code
			if choice == "link_existing" {
				if !group {
					a.appendProjectContextNote(ctx, t, p.UserID, resultID, proposal.ContextNote)
				}
				a.changeProjectMembers(ctx, t, p, resultID, group, input{"member_relations": relationPayload([]memberRelation{{BotID: bot, RelationDescription: proposal.RelationDescription}})})
				resultText = localized(lang, "已加入 ["+resultCode+"] "+name+"。", "Joined ["+resultCode+"] "+name+".")
			} else {
				b, err := json.Marshal([]string{bot})
				must(err)
				a.changeProjectMembers(ctx, t, p, resultID, group, input{"unlink_bot_ids": b})
				resultText = localized(lang, "已退出 ["+resultCode+"] "+name+"。", "Left ["+resultCode+"] "+name+".")
			}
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
		changed(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, resultText)
		cardStatus := "confirmed"
		if choice == "skip" {
			cardStatus = "canceled"
		}
		settleDecision(ctx, t, p.UserID, session, i.str("activity_id"), cardStatus)
	})
	if stale {
		jsonOut(w, 409, map[string]any{"code": "PROJECT_RELATION_EXPIRED", "error": resultText, "session_id": session})
		return
	}
	jsonOut(w, 200, map[string]any{"session_id": session, "code": resultCode, "entity_id": resultID, "text": resultText})
}
