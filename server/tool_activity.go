package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"slices"

	"github.com/antu58/paico/packages/protocol"
)

type toolStep struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	English string `json:"label_en"`
	Status  string `json:"status"`
}

// Only trusted catalog labels reach the conversation. Neither search terms
// nor third-party action names, arguments or results enter the activity row.
func toolLabel(tool string) (string, string) {
	switch tool {
	case "find_actions":
		return "查找工具", "Finding tools"
	case "read_memory_index":
		return "搜索记忆", "Searching memory"
	case "remember_fact":
		return "记录记忆", "Saving memory"
	case "forget_fact":
		return "更新记忆", "Updating memory"
	case "lookup_nodes":
		return "查看设备", "Checking devices"
	case "lookup_bots":
		return "查找派派", "Finding Pais"
	case "list_tasks":
		return "查看任务", "Checking tasks"
	case "web_search":
		return "搜索网页", "Searching the web"
	case "fetch_content":
		return "读取网页", "Reading a page"
	case "dispatch_worker":
		return "派发设备任务", "Dispatching a device task"
	case "send_to_bot":
		return "联系其他派派", "Contacting another Pai"
	case "ask_task":
		return "询问主人", "Asking the owner"
	}
	for _, op := range actionCatalog {
		if op.Backend == tool {
			return op.Label, op.LabelEN
		}
	}
	return "使用工具", "Using a tool"
}

// One bounded row per turn. Successful handoffs have their own authoritative
// cards, so the pending step leaves the summary when its card takes over.
func (a *app) toolActivity(ctx context.Context, x *hostTurn, v protocol.TurnStreamPayload) {
	if v.Tool == "" || len(x.grant) == 0 || v.Tool != "find_actions" && !slices.Contains(x.grant, v.Tool) || len(v.StepID) != 64 {
		return
	}
	if _, err := hex.DecodeString(v.StepID); err != nil {
		return
	}
	c := x.call
	mid := digest("tools:" + c.Session + ":" + c.Turn)[:32]
	key := digest(mid + ":" + v.Tool + ":" + v.StepID)[:32]
	steps := slices.Clone(x.steps)
	n := len(steps)
	switch v.Status {
	case "running":
		if n >= 12 || n > 0 && steps[n-1].Status == "running" || slices.ContainsFunc(steps, func(s toolStep) bool { return s.ID == key }) {
			return
		}
		label, en := toolLabel(v.Tool)
		steps = append(steps, toolStep{key, label, en, v.Status})
	case "staged", "duplicate", "succeeded", "failed":
		if n == 0 || steps[n-1].ID != key || steps[n-1].Status != "running" {
			return
		}
		if v.Status != "failed" && (v.Tool == "remember_fact" || v.Tool == "forget_fact") {
			if v.Status == "duplicate" {
				steps[n-1].Label, steps[n-1].English = "记忆已存在", "Memory already exists"
			} else {
				steps[n-1].Label, steps[n-1].English = "记忆已暂存", "Memory staged"
			}
			v.Status = "succeeded"
		} else if v.Status == "staged" || v.Status == "duplicate" {
			return
		}
		steps[n-1].Status = v.Status
		if v.Status == "succeeded" {
			switch v.Tool {
			case "dispatch_worker", "send_to_bot", "ask_task", "publish_artifact", "reference_files", "propose_transfer":
				steps = steps[:n-1]
			}
		}
	default:
		return
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		if !x.publicSource(ctx, t) {
			return
		}
		if len(steps) == 0 {
			exec(ctx, t, `DELETE FROM session_messages WHERE id=$1 AND session_id=$2 AND role='system' AND queue_input ? 'tool_steps'`, mid, c.Session)
		} else if n == 0 {
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,created_at,engine_switch,queue_input)
 VALUES($1,$2,'system','',clock_timestamp(),'null',jsonb_build_object('activity_turn_id',$3::text,'tool_steps',$4::jsonb))`, mid, c.Session, c.Turn, mustJSON(steps))
		} else {
			// An INSERT ... ON CONFLICT would fire the session placement
			// trigger and bump the conversation revision on every update.
			exec(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{tool_steps}',$3)
 WHERE id=$1 AND session_id=$2 AND role='system' AND queue_input ? 'tool_steps'`, mid, c.Session, mustJSON(steps))
		}
		onTransactionCommit(t, func() {
			x.seq, x.steps = v.Seq, steps
			if stream := a.chatStreams.get(c.Actor.UserID, c.Session, c.Turn); stream != nil {
				stream.markBody()
			}
		})
	})
}
