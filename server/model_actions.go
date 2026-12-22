package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/runtime/bot-runtime/actions"
)

// Catalog is compiled into Core and shipped with the runtime. Only its public
// schemas cross MCP. A caller cannot supply a schema, backend or callback URL.
type actionField struct {
	Type                                                       string
	Enum                                                       []string
	MinLength, MaxLength, Minimum, Maximum, MinItems, MaxItems int
	Pattern                                                    string
	Items                                                      *actionField
	AdditionalProperties                                       *actionField
	Properties                                                 map[string]actionField
	Required                                                   []string
}
type actionContract struct {
	Label        string
	LabelEN      string `json:"label_en"`
	Backend      string
	Properties   map[string]actionField
	Required     []string
	AnyOf, OneOf [][]string
	Timing       bool
	Host         bool
	Internal     bool
	Upkeep       bool
}

var actionCatalog = func() map[string]actionContract {
	var catalog map[string]actionContract
	must(json.Unmarshal(actions.Catalog, &catalog))
	return catalog
}()

// Host v1 calls these backends by name. Use the same closed input contract as use_action.
var hostActions = func() map[string]string {
	m := map[string]string{}
	for name, op := range actionCatalog {
		if op.Host {
			m[op.Backend] = name
		}
	}
	return m
}()

func validateFields(data input, fields map[string]actionField, required []string) {
	require(data != nil, 400, "expected input object")
	for _, k := range required {
		require(data[k] != nil, 400, "missing "+k)
	}
	for k, v := range data {
		field, ok := fields[k]
		require(ok, 400, "input: expected only declared action fields")
		field.validate(k, v)
	}
}
func (f actionField) validate(key string, v json.RawMessage) {
	bad := "invalid " + key + ": expected " + f.Type
	require(string(v) != "null", 400, bad)
	switch f.Type {
	case "string":
		var s string
		require(json.Unmarshal(v, &s) == nil, 400, bad)
		n := utf8.RuneCountInString(s)
		require(n >= f.MinLength && (f.MaxLength == 0 || n <= f.MaxLength) && (f.Enum == nil || slices.Contains(f.Enum, s)), 400, bad)
		if f.Pattern != "" {
			require(regexp.MustCompile(f.Pattern).MatchString(s), 400, bad+" matching "+f.Pattern)
		}
	case "integer":
		var n int
		require(json.Unmarshal(v, &n) == nil && n >= f.Minimum && (f.Maximum == 0 || n <= f.Maximum), 400, bad)
	case "boolean":
		require(string(v) == "true" || string(v) == "false", 400, bad)
	case "object":
		var obj input
		require(json.Unmarshal(v, &obj) == nil, 400, bad)
		if f.AdditionalProperties != nil {
			for _, value := range obj {
				f.AdditionalProperties.validate(key, value)
			}
		} else {
			validateFields(obj, f.Properties, f.Required)
		}
	case "array":
		var items []json.RawMessage
		require(json.Unmarshal(v, &items) == nil && len(items) >= f.MinItems && (f.MaxItems == 0 || len(items) <= f.MaxItems), 400, bad)
		for n, item := range items {
			f.Items.validate(key+"["+strconv.Itoa(n)+"]", item)
		}
	default:
		fail(400, bad)
	}
}

func (a *app) authorizeAction(ctx context.Context, call callContext, i input) (context.Context, string, input) {
	action := i.raw("action")
	if strings.HasPrefix(action, "mcp.") {
		ctx = a.authorizeTool(ctx, call, "call_mcp_tool")
		require(len(i) == 2 && len(i["input"]) > 0 && len(i["input"]) <= 128<<10 && i["input"][0] == '{', 400, "expected MCP input object")
		return ctx, "call_mcp_tool", i
	}
	op, ok := actionCatalog[action]
	require(ok && op.Upkeep == (call.Permission == "memory_upkeep"), 403, "action unavailable")
	// Only these two actions need validated input to select the actual grant.
	dynamic := action == "cards.send" || action == "memory"
	if !dynamic {
		ctx = a.authorizeTool(ctx, call, op.Backend)
	}
	tool, data := op.actionInput(i)
	if dynamic {
		if tool == "ask_project_task" && call.pass().mode == "none" {
			tool, data = "request_external_admission", input{"task": data["question"]}
		}
		ctx = a.authorizeTool(ctx, call, tool)
	}
	return ctx, tool, data
}

func (op actionContract) actionInput(i input) (string, input) {
	scheduleFields(i, "action", "input")
	var data input
	require(json.Unmarshal(i["input"], &data) == nil, 400, "expected input object")
	if i.raw("action") == "cards.send" {
		for _, field := range []string{"attachments", "secret_refs", "options"} {
			var refs []json.RawMessage
			if json.Unmarshal(data[field], &refs) == nil && refs != nil && len(refs) == 0 {
				delete(data, field)
			}
		}
	}
	validateFields(data, op.Properties, op.Required)
	for _, group := range [][][]string{op.AnyOf, op.OneOf} {
		if group == nil {
			continue
		}
		count := 0
		for _, keys := range group {
			if !slices.ContainsFunc(keys, func(k string) bool { return data[k] == nil }) {
				count++
			}
		}
		require(count > 0 && (op.OneOf == nil || count == 1), 400, "invalid action parameter combination")
	}
	if op.Timing {
		field := map[string]string{"once": "run_at", "cron": "cron_expr", "interval": "interval_seconds"}[data.str("schedule_kind")]
		require(data[field] != nil, 400, "missing "+field)
	}
	if op.Backend == "create_skill" || op.Backend == "update_skill" {
		switch data.str("scope") {
		case "pai":
			data["scope"] = jsonString("bot")
		case "device":
			data["scope"] = jsonString("worker")
		}
	}
	if op.Backend == "create_pai" {
		require(data.str("name") != "" && data.str("summary") != "" && data.str("persona") != "", 400, "incomplete Pai profile")
		require(!strings.EqualFold(data.str("role_type"), "secretary"), 400, "reserved role")
	}
	if i.raw("action") == "memory" {
		return memoryActionInput(data)
	}
	if i.raw("action") == "cards.send" {
		target, body := data.str("to"), data.str("description")
		require(body != "", 400, "description: expected work or question")
		delete(data, "description")
		delete(data, "to")
		switch {
		case target == "owner":
			require(utf8.RuneCountInString(body) <= 4000, 400, "description: expected at most 4000 characters")
			scheduleFields(data, "task_id", "task_code", "expected_version", "options", "need_callback")
			require(scheduleBool(data, "need_callback", true), 400, "need_callback: owner requires true")
			delete(data, "need_callback")
			data["question"] = mustJSON(body)
			return "ask_project_task", data
		case strings.HasPrefix(target, "pai:"):
			scheduleFields(data, "task_id", "task_code", "project_id", "project_code", "title", "target_task_id", "target_activity", "target_session_id", "depends_on_id", "need_callback", "attachments")
			data["pai"] = mustJSON(required(strings.TrimPrefix(target, "pai:")))
			data["body"], data["kind"] = mustJSON(body), mustJSON("delegate")
			if data["title"] == nil {
				data["title"] = mustJSON(textPreview(body, 120))
			}
			if v := data["need_callback"]; v != nil {
				data["expect_reply"] = v
				delete(data, "need_callback")
			}
			op.Backend = "send_to_bot"
		case target == "device" || strings.HasPrefix(target, "device:"):
			require(len(body) <= 32768, 400, "description: expected at most 32768 UTF-8 bytes")
			scheduleFields(data, "task_id", "task_code", "project_id", "project_code", "title", "local_path", "attachments", "need_callback", "secret_refs")
			if target != "device" {
				data["device"] = mustJSON(required(strings.TrimPrefix(target, "device:")))
			}
			data["goal"] = mustJSON(body)
			op.Backend = "dispatch_worker"
		default:
			fail(400, "invalid target")
		}
	}
	if i.raw("action") == "cards.finish" {
		data["collaboration_id"] = data["card_id"]
		delete(data, "card_id")
		if data.str("status") == "done" {
			data["status"] = mustJSON("completed")
		}
	}
	// Translate only enumerated keys. Preserve arbitrary user-authored strings.
	for public, internal := range map[string]string{
		"activity": "worker_id", "target_activity": "target_worker_id",
		"device": "node_id", "goal": "task", "pai": "to_bot_id", "pai_id": "bot_id", "executor_pai_id": "executor_bot_id", "executor_pai_name": "executor_bot_name",
	} {
		if v, ok := data[public]; ok {
			data[internal] = v
			delete(data, public)
		}
	}

	return op.Backend, data
}

// Resolve the direct memory tool to an existing Core operation. Check the
// selected operation's own grant, not just the find permission on the union.
func memoryActionInput(in input) (string, input) {
	op := in.str("op")
	delete(in, "op")
	if op == "find" {
		scheduleFields(in, "id", "query", "offset")
		return "read_memory_index", in
	}
	scheduleFields(in, "text", "id", "rev")
	data := input{}
	if op != "add" {
		data["action"] = mustJSON(op)
	}
	for k, v := range map[string]string{"text": "note", "id": "entry_id", "rev": "expected_revision"} {
		if in[k] != nil {
			data[v] = in[k]
		}
	}
	return "save_memory", data
}

// Apply only to serialized event metadata, never rewrite authored documents.
func modelEvent(data json.RawMessage) string {
	var event any
	must(json.Unmarshal(data, &event))
	projectModelEvent(event)
	return string(mustJSON(event))
}

var publicEventKeys = func() map[string]string {
	var terms map[string]string
	must(json.Unmarshal(actions.Vocabulary, &terms))
	return terms
}()

func projectModelEvent(event any) {
	switch v := event.(type) {
	case []any:
		for _, item := range v {
			projectModelEvent(item)
		}
	case map[string]any:
		for key, item := range v {
			projectModelEvent(item)
			if label, ok := publicEventKeys[key]; ok {
				delete(v, key)
				v[label] = item
			}
			switch key {
			case "kind", "type", "event", "scope", "activity_type", "decision_kind", "code", "action", "status", "reason", "error":
				if s, ok := item.(string); ok {
					code, _, _ := strings.Cut(s, ":")
					if mapped := publicEventKeys[code]; mapped != "" {
						v[key] = mapped + strings.TrimPrefix(s, code)
					}
				}
			}
		}
	}
}

func taskProjectID(ctx context.Context, q querier, user string, i input) string {
	project := i.str("project_id")
	if project != "" {
		safeID(project)
	}
	var code string
	scheduleString(i, "project_code", &code)
	if code = strings.ToUpper(code); code != "" {
		require(len(code) <= 64 && !strings.HasPrefix(code, "PG-"), 400, "a project code is required")
		var resolved string
		must(q.QueryRowContext(ctx, "SELECT id FROM projects WHERE user_id=$1 AND code=$2", user, code).Scan(&resolved))
		require(project == "" || project == resolved, 400, "project identity mismatch")
		return resolved
	}
	return project
}

// Names are conveniences, not authority. Resolve within the admitted account;
// the normal action transaction still checks the selected ID and ownership.
func resolveActionTarget(ctx context.Context, q *sql.DB, c callContext, i input) {
	for _, key := range []string{"node_id", "to_bot_id"} {
		if _, ok := i[key]; !ok {
			continue
		}
		value := required(i.str(key))
		query := `SELECT id FROM agent_nodes WHERE user_id=$1 AND (id=$2 OR lower(name)=lower($2) OR lower(alias)=lower($2))`
		if key == "to_bot_id" {
			i[key] = mustJSON(resolvePaiTarget(ctx, q, c.Actor.UserID, value))
			continue
		}
		rows, err := q.QueryContext(ctx, query+" ORDER BY (id=$2) DESC,id LIMIT 2", c.Actor.UserID, value)
		must(err)
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var key string
			must(rows.Scan(&key))
			ids = append(ids, key)
		}
		must(rows.Err())
		require(len(ids) > 0, 404, "target not found")
		require(len(ids) == 1 || ids[0] == value, 409, "ambiguous name; select a device by id")
		i[key] = mustJSON(ids[0])
	}
}
