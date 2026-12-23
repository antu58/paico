package main

import (
	"slices"
	"testing"
)

func TestToolPolicySecretWrites(t *testing.T) {
	direct := callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()}
	for _, origin := range []string{originOwner, originWebhook, originIM} {
		c := direct
		if origin != originOwner {
			c.RootOrigin, c.WorkspaceWriteMode, c.IngressID, c.TrustMode = origin, "ingress", id(), fullTrust
			c.SourceMessageID = c.IngressID
		}
		payload := map[string]any{}
		c.issueTools(payload)
		for _, tool := range []string{"save_secret", "list_secrets"} {
			if slices.Contains(payload["allowed_tools"].([]string), tool) != (origin == originOwner) {
				t.Fatal("wrong grant", origin, tool)
			}
		}
	}
}

func TestSecretActions(t *testing.T) {
	f, _, mid := personalFixture(t)
	c := f.a.calls[f.sender]
	c.SourceMessageID = mid
	f.a.calls[f.sender] = c
	save := map[string]any{"name": "BUILD_KEY", "value": id(), "node_id": "fixture-host"}
	got := f.tool(f.sender, "save_secret", save, 201)
	if len(got) != 2 || got["name"] != "BUILD_KEY" || got["node_id"] != "fixture-host" {
		t.Fatal("incorrect save projection")
	}
	f.tool(f.sender, "save_secret", save, 409)
	for _, origin := range []string{originWebhook, originIM} {
		c.RootOrigin, c.IngressID, c.WorkspaceWriteMode, c.TrustMode = origin, mid, "ingress", fullTrust
		f.a.calls[f.sender] = c
		f.tool(f.sender, "save_secret", save, 403)
		f.tool(f.sender, "use_action", map[string]any{"action": "secrets.save", "input": save}, 403)
	}
}
