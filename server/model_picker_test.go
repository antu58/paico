package main

import (
	"slices"
	"strings"
	"testing"
)

func TestModelPickerLabels(t *testing.T) {
	a := &app{}
	key, other := "key_"+id(), "key_"+id()
	rows := []modelAccount{{ID: key, Name: "团队", Provider: "google"}, {ID: other, Name: "团队", Provider: "openai"}, {ID: googleID}, {ID: codexAccount}}
	first := a.publicSources(rows)
	if first[key].Kind != "api_key" || first[key].DisplayName == first[other].DisplayName || first[googleID].DisplayName != "Google" || first[codexAccount].DisplayName != "OpenAI" || first[codexAccount].Kind != "oauth_openai" {
		t.Fatal(first)
	}
	rows[1].Status = "unavailable"
	slices.Reverse(rows)
	if a.publicSources(rows)[key] != first[key] {
		t.Fatal("renumbered after partial failure")
	}
	for _, label := range []string{"", " ", "owner@example.invalid", "https://example.invalid", "host.invalid", "sk-abcdefghijk", "Bearer sample", "Token Private", "key_" + id(), id(), "账号 123", "内部编号", "50%", "x\nname", "abc\u202edef"} {
		s := a.publicSources([]modelAccount{{ID: key, Name: label}})[key]
		if s.Name != "自定义来源" || !strings.HasPrefix(s.DisplayName, "自定义来源 · ") {
			t.Errorf("unsafe label accepted: %q", label)
		}
	}
}
