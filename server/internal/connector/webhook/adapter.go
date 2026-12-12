package webhook

import (
	"encoding/json"
	"net/http"
	"strings"
)

func webhookNested(obj map[string]any, path ...string) string {
	var raw any = obj
	for _, key := range path {
		m, ok := raw.(map[string]any)
		if !ok {
			return ""
		}
		raw = m[key]
	}
	switch v := raw.(type) {
	case string:
		return v
	case json.Number:
		return string(v)
	default:
		return ""
	}
}
func IDs(adapter string, h http.Header, obj map[string]any) (delivery, event string) {
	for _, k := range []string{"X-Skiff-Delivery-Id", "webhook-id", "X-GitHub-Delivery", "X-Gitlab-Event-UUID", "Linear-Delivery"} {
		if delivery = strings.TrimSpace(h.Get(k)); delivery != "" {
			break
		}
	}
	if delivery == "" {
		delivery = webhookNested(obj, "delivery_id")
	}
	if event = strings.TrimSpace(h.Get("X-Skiff-Event-Key")); event == "" {
		event = webhookNested(obj, "event_key")
	}
	if delivery == "" && adapter == "stripe" {
		delivery = webhookNested(obj, "id")
	}
	if event != "" {
		return
	}
	// Natural keys identify the incident/issue/object, not the individual
	// delivery; repeated updates to the same object stay in one conversation.
	pair := func(a, b string) string {
		if a != "" && b != "" {
			return a + ":" + b
		}
		return ""
	}
	first := func(values ...string) string {
		for _, v := range values {
			if v != "" {
				return v
			}
		}
		return ""
	}
	switch adapter {
	case "github":
		event = pair(webhookNested(obj, "repository", "id"), webhookNested(obj, "issue", "number"))
		event = first(event, pair(webhookNested(obj, "repository", "id"), webhookNested(obj, "pull_request", "number")), webhookNested(obj, "issue", "id"), webhookNested(obj, "pull_request", "id"))
	case "gitlab":
		event = first(pair(webhookNested(obj, "project", "id"), webhookNested(obj, "object_attributes", "iid")), webhookNested(obj, "object_attributes", "id"))
	case "sentry":
		event = first(webhookNested(obj, "data", "issue", "id"), webhookNested(obj, "data", "event", "groupID"), webhookNested(obj, "data", "event", "groupId"))
	case "linear":
		event = first(webhookNested(obj, "data", "issueId"), webhookNested(obj, "data", "issue", "id"), webhookNested(obj, "data", "id"))
	case "pagerduty":
		event = first(webhookNested(obj, "event", "data", "incident", "id"), webhookNested(obj, "event", "data", "id"))
	case "stripe":
		event = webhookNested(obj, "data", "object", "id")
	}
	return
}

func DecodeObject(body []byte) map[string]any {
	var obj map[string]any
	d := json.NewDecoder(strings.NewReader(string(body)))
	d.UseNumber()
	if d.Decode(&obj) != nil || !json.Valid(body) {
		return nil
	}
	return obj
}
