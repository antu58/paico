package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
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
	Bridge       bool
	Targets      map[string]struct {
		Backend string
		Fields  []string
	}
	Host     bool
	Internal bool
	Upkeep   bool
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

// Host v1 carries a granted operation, never an arbitrary use_action envelope.
var bridgeActions = func() map[string]string {
	m := map[string]string{}
	for name, op := range actionCatalog {
		if !op.Bridge {
			continue
		}
		if len(op.Targets) == 0 {
			m[op.Backend] = name
		}
		for _, route := range op.Targets {
			m[route.Backend] = name
		}
	}
	return m
}()

func validateFields(data input, fields map[string]actionField, required []string, routed bool) {
	argument(data != nil, 400, argInvalidObject, "expected input object")
	for _, k := range required {
		argument(data[k] != nil, 400, argMissingField, "missing "+k)
	}
	for k, v := range data {
		field, ok := fields[k]
		if !ok {
			hint := "Use only declared fields."
			if !routed {
				hint = "Allowed fields: " + strings.Join(slices.Sorted(maps.Keys(fields)), ", ")
			}
			argument(false, 400, argUnknownField, hint)
		}
		field.validate(k, v)
	}
}
func (f actionField) validate(key string, v json.RawMessage) {
	bad := "invalid " + key + ": expected " + f.Type
	argument(string(v) != "null", 400, argInvalidField, bad)
	switch f.Type {
	case "string":
		var s string
		argument(json.Unmarshal(v, &s) == nil, 400, argInvalidField, bad)
		n := utf8.RuneCountInString(s)
		argument(n >= f.MinLength && (f.MaxLength == 0 || n <= f.MaxLength), 400, argInvalidLength, "Check length of "+key)
		argument(f.Enum == nil || slices.Contains(f.Enum, s), 400, argInvalidEnum, "Use an allowed value for "+key)
		if f.Pattern != "" {
			argument(regexp.MustCompile(f.Pattern).MatchString(s), 400, argInvalidField, "Check format of "+key)
		}
	case "integer":
		var n int
		argument(json.Unmarshal(v, &n) == nil && n >= f.Minimum && (f.Maximum == 0 || n <= f.Maximum), 400, argInvalidField, bad)
	case "boolean":
		argument(string(v) == "true" || string(v) == "false", 400, argInvalidField, bad)
	case "object":
		var obj input
		argument(json.Unmarshal(v, &obj) == nil, 400, argInvalidField, bad)
		if f.AdditionalProperties != nil {
			for _, value := range obj {
				f.AdditionalProperties.validate(key, value)
			}
		} else {
			validateFields(obj, f.Properties, f.Required, false)
		}
	case "array":
		var items []json.RawMessage
		argument(json.Unmarshal(v, &items) == nil, 400, argInvalidField, bad)
		argument(len(items) >= f.MinItems && (f.MaxItems == 0 || len(items) <= f.MaxItems), 400, argInvalidLength, "Check item count of "+key)
		for n, item := range items {
			f.Items.validate(key+"["+strconv.Itoa(n)+"]", item)
		}
	default:
		argument(false, 400, argInvalidField, bad)
	}
}

func (a *app) authorizeAction(ctx context.Context, call callContext, i input) (context.Context, string, input) {
	action := i.raw("action")
	if strings.HasPrefix(action, "mcp.") {
		ctx = a.authorizeTool(ctx, call, "call_mcp_tool")
		argument(len(i) == 2 && len(i["input"]) > 0 && len(i["input"]) <= 128<<10 && i["input"][0] == '{', 400, argInvalidObject, "expected MCP input object")
		return ctx, "call_mcp_tool", i
	}
	op, ok := actionCatalog[action]
	require(action != "remote.call" && action != "remote.find" && ok && !protocol.IsMemoryTool(op.Backend) && op.Upkeep == (call.Permission == "memory_upkeep"), 403, "action unavailable")
	dynamic := action == "cards.send"
	if !dynamic {
		ctx = a.authorizeTool(ctx, call, op.Backend)
	}
	tool, data := op.actionInput(i)
	if dynamic {
		ctx = a.authorizeTool(ctx, call, tool)
	}
	return ctx, tool, data
}

func (op actionContract) actionInput(i input) (string, input) {
	scheduleFields(i, "action", "input")
	var data input
	argument(json.Unmarshal(i["input"], &data) == nil, 400, argInvalidObject, "expected input object")
	if i.raw("action") == "cards.send" {
		for _, field := range []string{"attachments", "secret_refs", "options"} {
			var refs []json.RawMessage
			if json.Unmarshal(data[field], &refs) == nil && refs != nil && len(refs) == 0 {
				delete(data, field)
			}
		}
	}
	validateFields(data, op.Properties, op.Required, op.Targets != nil)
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
		argument(count > 0 && (op.OneOf == nil || count == 1), 400, argInvalidCombination, "invalid action parameter combination")
	}
	if op.Timing {
		field := map[string]string{"once": "run_at", "cron": "cron_expr", "interval": "interval_seconds"}[data.str("schedule_kind")]
		argument(data[field] != nil, 400, argMissingField, "missing "+field)
	}
	if op.Backend == "create_skill" || op.Backend == "update_skill" {
		switch data.str("scope") {
		case "pai":
			data["scope"] = jsonString("bot")
		case "device":
			data["scope"] = jsonString("worker")
		}
	}
	if op.Backend == "update_self_profile" {
		for field := range data {
			argument(data.str(field) != "", 400, argInvalidField, "Provide nonblank "+field)
		}
	}
	if op.Backend == "create_pai" {
		require(data.str("name") != "" && data.str("summary") != "" && data.str("persona") != "", 400, "incomplete Pai profile")
		require(!strings.EqualFold(data.str("role_type"), "secretary"), 400, "reserved role")
	}
	if i.raw("action") == "cards.send" {
		target, body := data.str("to"), data.str("description")
		description := data["description"]
		argument(body != "", 400, argInvalidField, "description: expected work or question")
		delete(data, "description")
		delete(data, "to")
		kind, _, _ := strings.Cut(target, ":")
		route := op.Targets[kind]
		for key := range data {
			if !slices.Contains(route.Fields, key) {
				panic(apiError{status: 400, reason: argForbiddenField, forbiddenField: key, message: "Remove " + key + " for this target."})
			}
		}
		op.Backend = route.Backend
		switch kind {
		case "owner":
			argument(utf8.RuneCountInString(body) <= 4000, 400, argInvalidLength, "description: expected at most 4000 characters")
			argument(scheduleBool(data, "need_callback", true), 400, argInvalidField, "need_callback: owner requires true")
			delete(data, "need_callback")
			data["question"] = mustJSON(body)
		case "pai":
			argument(utf8.RuneCountInString(body) <= 32000, 400, argInvalidLength, "description: expected at most 32000 characters")
			data["pai"] = mustJSON(required(strings.TrimPrefix(target, "pai:")))
			data["body"], data["kind"] = mustJSON(body), mustJSON("delegate")
			if data["title"] == nil {
				data["title"] = mustJSON(textPreview(body, 120))
			}
			if v := data["need_callback"]; v != nil {
				data["expect_reply"] = v
				delete(data, "need_callback")
			}
		case "device":
			if target != "device" {
				data["device"] = mustJSON(required(strings.TrimPrefix(target, "device:")))
			}
			data["goal"] = description
		default:
			argument(false, 400, argInvalidField, "invalid target")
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

// Names are conveniences, not authority. Resolve within the admitted account;
// the normal action transaction still checks the selected ID and ownership.
func resolveActionTarget(ctx context.Context, q *sql.DB, c callContext, i input) {
	for _, key := range []string{"node_id", "to_bot_id"} {
		if _, ok := i[key]; !ok {
			continue
		}
		value := required(i.str(key))
		if key == "to_bot_id" {
			i[key] = mustJSON(resolvePaiTarget(ctx, q, c.Actor.UserID, value))
		} else {
			i[key] = mustJSON(resolveDeviceTarget(ctx, q, c.Actor, value, false))
		}
	}
}

func resolveDeviceTarget(ctx context.Context, q querier, p actor, value string, host bool) string {
	// Keep exact IDs even for unsupported devices: prepareTarget owns readiness errors.
	var nodes []executionNode
	must(json.Unmarshal(many(ctx, q, `SELECT id,coalesce(nullif(alias,''),name) AS name FROM agent_nodes
		WHERE user_id=$1 AND (id=$2 OR lower(btrim(name))=lower($2) OR lower(btrim(alias))=lower($2))
		AND (NOT $3 OR (owner_subject=$4 AND (id=$2 OR host_protocol=1)))
		ORDER BY (id=$2) DESC,id`, p.UserID, value, host, p.Subject), &nodes))
	if len(nodes) == 0 {
		if host {
			panic(hostError{protocol.CodeHostNotFound, value, false})
		}
		fail(404, "target not found")
	}
	if len(nodes) > 1 && nodes[0].ID != value {
		if host {
			panic(executionRouteError{route: executionRoute{Status: "select_node", Options: nodes}})
		}
		fail(409, "AMBIGUOUS_DEVICE: multiple devices match; select a device by id")
	}
	requireDeviceWork(ctx, q, p.UserID, nodes[0].ID)
	return nodes[0].ID
}
