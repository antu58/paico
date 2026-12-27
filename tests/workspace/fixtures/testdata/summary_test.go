package push

import "testing"

func TestSummaryAlert(t *testing.T) {
	m := Message{Title: "小派", Body: "周报已整理好。", DeepLink: "skiff://bot/fixture/session/demo"}
	payload := buildAPNsPayload(m, nil)
	alert := payload["aps"].(map[string]any)["alert"].(map[string]any)
	if alert["title"] != m.Title || alert["body"] != m.Body || payload["deep_link"] != m.DeepLink {
		t.Fatal("alert or link changed")
	}
}
