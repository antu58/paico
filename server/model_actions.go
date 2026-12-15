package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/runtime/bot-runtime/actions"
)

// Catalog is compiled into Core and shipped with the runtime. Only its public
// schemas cross MCP. A caller cannot supply a schema, backend or callback URL.
type actionField struct {
	Type                                             string
	Enum                                             []string
	MinLength, MaxLength, Minimum, Maximum, MinItems int
	Pattern                                          string
	Items                                            *actionField
	Properties                                       map[string]actionField
	Required                                         []string
}
type actionContract struct {
	Label        string
	LabelEN      string `json:"label_en"`
	Backend      string
	Properties   map[string]actionField
	Required     []string
	AnyOf, OneOf [][]string
	Timing       bool
}

var actionCatalog = func() map[string]actionContract {
	var catalog map[string]actionContract
	must(json.Unmarshal(actions.Catalog, &catalog))
	return catalog
}()

func validateFields(data input, fields map[string]actionField, required []string) {
	require(data != nil, 400, "expected input object")
	for _, k := range required {
		require(data[k] != nil, 400, "missing "+k)
	}
	for k, v := range data {
		field, ok := fields[k]
		require(ok, 400, "unexpected action parameter")
		field.validate(k, v)
	}
}
func (f actionField) validate(key string, v json.RawMessage) {
	bad := "invalid " + key
	require(string(v) != "null", 400, bad)
	switch f.Type {
	case "string":
		var s string
		require(json.Unmarshal(v, &s) == nil, 400, bad)
		n := utf8.RuneCountInString(s)
		require(n >= f.MinLength && (f.MaxLength == 0 || n <= f.MaxLength) && (f.Enum == nil || slices.Contains(f.Enum, s)), 400, bad)
		if f.Pattern != "" {
			require(regexp.MustCompile(f.Pattern).MatchString(s), 400, bad)
		}
	case "integer":
		var n int
		require(json.Unmarshal(v, &n) == nil && n >= f.Minimum && (f.Maximum == 0 || n <= f.Maximum), 400, bad)
	case "boolean":
		require(string(v) == "true" || string(v) == "false", 400, bad)
	case "object":
		var obj input
		require(json.Unmarshal(v, &obj) == nil, 400, bad)
		validateFields(obj, f.Properties, f.Required)
	case "array":
		var items []json.RawMessage
		require(json.Unmarshal(v, &items) == nil && len(items) >= f.MinItems, 400, bad)
		for _, item := range items {
			f.Items.validate(key, item)
		}
	default:
		fail(400, bad)
	}
}

func actionInput(i input) (string, input) {
	scheduleFields(i, "action", "input")
	op, ok := actionCatalog[i.raw("action")]
	require(ok, 403, "action unavailable")
	var data input
	require(json.Unmarshal(i["input"], &data) == nil, 400, "expected input object")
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
	// Translate only enumerated keys. Preserve arbitrary user-authored strings.
	for public, internal := range map[string]string{
		"activity": "worker_id", "target_activity": "target_worker_id", "default_engine": "default_worker_engine",
		"device": "node_id", "goal": "task", "pai": "to_bot_id", "pai_id": "bot_id", "executor_pai_id": "executor_bot_id", "executor_pai_name": "executor_bot_name",
		"save_action": "action", "relation_action": "action",
	} {
		if v, ok := data[public]; ok {
			data[internal] = v
			delete(data, public)
		}
	}
	if raw, ok := data["filters"]; ok {
		var filters input
		must(json.Unmarshal(raw, &filters))
		if ids, ok := filters["device_ids"]; ok {
			filters["node_ids"] = ids
			delete(filters, "device_ids")
		}
		data["filters"] = mustJSON(filters)
	}
	if strings.HasPrefix(i.raw("action"), "skills.") {
		switch data.str("scope") {
		case "pai":
			data["scope"] = mustJSON("bot")
		case "device":
			data["scope"] = mustJSON("worker")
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

var publicEventKeys = map[string]string{
	"worker_id": "activity", "target_worker_id": "target_activity", "worker_ids": "activity_ids",
	"node_id": "device", "bot_id": "pai_id", "bot_name": "pai_name", "target_bot_id": "target_pai_id",
	"target_bot_name": "target_pai_name", "worker": "device", "worker_receipt": "my_device_result",
	"worker_status": "device_status", "default_worker_engine": "default_engine",
}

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
			case "kind", "type", "event", "scope", "activity_type":
				if s, ok := item.(string); ok && publicEventKeys[s] != "" {
					v[key] = publicEventKeys[s]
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
		query := `SELECT id FROM agent_nodes WHERE user_id=$1 AND (id=$2 OR lower(name)=lower($2) OR lower(alias)=lower($2))`
		if key == "to_bot_id" {
			query = `SELECT id FROM bots WHERE user_id=$1 AND deleted_at IS NULL AND deleting_at IS NULL AND (id=$2 OR lower(name)=lower($2))`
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
		require(len(ids) == 1 || ids[0] == value, 409, "ambiguous name; select a device or Pai by id")
		i[key] = mustJSON(ids[0])
	}
}
