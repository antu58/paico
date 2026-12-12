package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"
)

var deviceEventTypes = []string{"device.joined", "device.offline", "device.online"}
var eventDeviceTypes = []string{"desktop", "server", "ios", "android", "cloud"}

type eventFilters struct {
	DeviceTypes []string `json:"device_types,omitempty"`
	NodeIDs     []string `json:"node_ids,omitempty"`
}

func parseEventFilters(raw json.RawMessage) eventFilters {
	var fields input
	require(json.Unmarshal(raw, &fields) == nil && fields != nil, 400, "filters 必须是对象")
	var filters eventFilters
	for name, value := range fields {
		var values []string
		require(json.Unmarshal(value, &values) == nil && values != nil && len(values) <= 100, 400, "filter 必须是字符串数组")
		seen := map[string]bool{}
		for _, v := range values {
			require(!seen[v], 400, "filter 包含重复值")
			seen[v] = true
			switch name {
			case "device_types":
				require(slices.Contains(eventDeviceTypes, v), 400, "无效设备类型")
			case "node_ids":
				require(validNode.MatchString(v), 400, "无效设备 ID")
			default:
				fail(400, "不支持的 filter: "+name)
			}
		}
		switch name {
		case "device_types":
			filters.DeviceTypes = values
		case "node_ids":
			filters.NodeIDs = values
		default:
			fail(400, "不支持的 filter: "+name)
		}
	}
	return filters
}

func (f eventFilters) matches(deviceType, nodeID string) bool {
	return (len(f.DeviceTypes) == 0 || slices.Contains(f.DeviceTypes, deviceType)) && (len(f.NodeIDs) == 0 || slices.Contains(f.NodeIDs, nodeID))
}

type eventSubscription struct {
	ID          string       `json:"id"`
	UserID      string       `json:"user_id"`
	BotID       string       `json:"bot_id"`
	EventType   string       `json:"event_type"`
	Filters     eventFilters `json:"filters"`
	Instruction string       `json:"instruction"`
	Enabled     bool         `json:"enabled"`
}

func (s *eventSubscription) apply(i input) {
	scheduleFields(i, "event_type", "filters", "instruction", "enabled")
	scheduleString(i, "event_type", &s.EventType)
	require(slices.Contains(deviceEventTypes, s.EventType), 400, "不支持的事件类型")
	if raw, ok := i["filters"]; ok {
		s.Filters = parseEventFilters(raw)
	}
	scheduleString(i, "instruction", &s.Instruction)
	require(utf8.RuneCountInString(s.Instruction) <= 4000 && !strings.ContainsRune(s.Instruction, 0), 400, "事件指令过长或无效")
	s.Enabled = scheduleBool(i, "enabled", s.Enabled)
}

func eventSubscriptions(ctx context.Context, q querier, user, bot string) map[string]any {
	return map[string]any{
		"subscriptions": many(ctx, q, `SELECT * FROM bot_event_subscriptions WHERE user_id=$1 AND bot_id=$2 ORDER BY created_at,id`, user, bot),
		"event_types":   deviceEventTypes,
		"filters":       map[string]any{"device_types": map[string]any{"type": "string[]", "values": eventDeviceTypes}, "node_ids": map[string]any{"type": "string[]", "description": "设备 ID；省略或空数组表示不限。多个筛选条件同时满足。"}},
	}
}

func (a *app) manageEventSubscription(ctx context.Context, p actor, bot, key, method string, i input) (any, int) {
	var result any
	status := 200
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(a.owner(ctx, t, p) && exists(ctx, t, `SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, bot), 403, "无权管理该派派订阅")
		switch method {
		case "GET":
			result = eventSubscriptions(ctx, t, p.UserID, bot)
		case "POST":
			s := eventSubscription{ID: id(), UserID: p.UserID, BotID: bot, Enabled: true}
			s.apply(i)
			exec(ctx, t, `INSERT INTO bot_event_subscriptions(id,user_id,bot_id,event_type,filters,instruction,enabled)
				VALUES($1,$2,$3,$4,$5::jsonb,$6,$7)`, s.ID, p.UserID, bot, s.EventType, string(mustJSON(s.Filters)), s.Instruction, s.Enabled)
			result = one(ctx, t, "SELECT * FROM bot_event_subscriptions WHERE id=$1", s.ID)
			status = 201
		case "PATCH":
			require(len(i) > 0, 400, "需要修改字段")
			var s eventSubscription
			must(json.Unmarshal(one(ctx, t, `SELECT * FROM bot_event_subscriptions WHERE id=$1 AND user_id=$2 AND bot_id=$3 FOR UPDATE`, key, p.UserID, bot), &s))
			oldType := s.EventType
			s.apply(i)
			exec(ctx, t, `UPDATE bot_event_subscriptions SET event_type=$2,filters=$3::jsonb,instruction=$4,enabled=$5,updated_at=now() WHERE id=$1`, key, s.EventType, string(mustJSON(s.Filters)), s.Instruction, s.Enabled)
			if oldType != s.EventType {
				exec(ctx, t, "DELETE FROM bot_event_subscription_cooldowns WHERE subscription_id=$1", key)
			}
			result = one(ctx, t, "SELECT * FROM bot_event_subscriptions WHERE id=$1", key)
		case "DELETE":
			changed(ctx, t, `DELETE FROM bot_event_subscriptions WHERE id=$1 AND user_id=$2 AND bot_id=$3`, key, p.UserID, bot)
			result = map[string]string{"status": "deleted"}
		}
	})
	return result, status
}

func (a *app) eventSubscriptionsHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	bot := safeID(r.PathValue("id"))
	key := r.PathValue("subscriptionId")
	if key != "" {
		safeID(key)
	}
	i := input{}
	if r.Method == "POST" || r.Method == "PATCH" {
		i = readInput(w, r)
	}
	result, status := a.manageEventSubscription(r.Context(), who(r), bot, key, r.Method, i)
	if r.Method == "DELETE" {
		w.WriteHeader(204)
		return
	}
	jsonOut(w, status, result)
}

func (a *app) eventSubscriptionTool(ctx context.Context, w http.ResponseWriter, call callContext, tool string, i input) bool {
	var method, key string
	switch tool {
	case "list_event_subscriptions":
		method = "GET"
		scheduleFields(i)
	case "create_event_subscription":
		method = "POST"
	case "update_event_subscription":
		method = "PATCH"
		key = safeID(i.str("subscription_id"))
		delete(i, "subscription_id")
	case "delete_event_subscription":
		method = "DELETE"
		scheduleFields(i, "subscription_id")
		key = safeID(i.str("subscription_id"))
	default:
		return false
	}
	require(!call.External && !call.IM && call.Webhook.ID == "" && call.Project == "" && (call.Permission == "plain_chat" || call.Permission == "full") && a.owner(ctx, a.db, call.Actor), 403, "仅工作台派派可管理订阅")
	// Only real workbench input can mutate subscriptions, even when a
	// forwarded event enters the same conversation at a later time.
	if method != "GET" {
		require(call.workspaceMode() == "direct" && call.Session != "" && call.Turn != "", 403, "仅主人工作台直发轮次可修改订阅")
	}
	result, status := a.manageEventSubscription(ctx, call.Actor, call.Bot, key, method, i)
	jsonOut(w, status, result)
	return true
}

func notifyDeviceJoined(ctx context.Context, t *sql.Tx, user, node string) {
	res, err := t.ExecContext(ctx, `UPDATE agent_nodes SET joined_notified_at=clock_timestamp() WHERE user_id=$1 AND id=$2 AND online AND joined_notified_at IS NULL`, user, node)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n == 1 {
		enqueueDeviceEvent(ctx, t, user, node, "device.joined")
	}
}

func backgroundSystemSource(raw json.RawMessage) bool {
	var source struct{ Kind string }
	return json.Unmarshal(raw, &source) == nil && (source.Kind == "business_event" || source.Kind == "schedule")
}
