package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPublicDeviceTools(t *testing.T) {
	input := DeviceTool{ID: "github", Name: "private", Installed: true, LoggedIn: true, AccountLabel: "test-user", AccountSource: "gh", Version: "2.81.0"}
	if t1 := PublicTools([]DeviceTool{input}, false)[0]; t1.Status != "logged_in" || t1.SupportsRemoteLogin || t1.Name != "GitHub" || t1.Version != input.Version {
		t.Fatal("bad offline public tool")
	}
	input.AccountLabel = "private@example.com"
	input.Version = "private"
	tools := PublicTools([]DeviceTool{{ID: "private"}, input}, true)
	b, _ := json.Marshal(tools)
	if strings.Contains(string(b), "private") || tools[0].Status != "logged_out" || !tools[0].SupportsRemoteLogin {
		t.Fatal("unsafe metadata")
	}
	if tool := PublicTools(nil, true)[0]; tool.Status != "not_installed" || tool.SupportsRemoteLogin {
		t.Fatal("missing binary declared ready")
	}
	for _, s := range []string{"?code=foo", "#foo", "/other", ".example.com"} {
		if ValidToolChallenge("github", GitHubDeviceURL+s, "AAAA-BBBB") {
			t.Fatal("untrusted destination")
		}
	}
	if ValidToolChallenge("github", GitHubDeviceURL, "not-device-code") || RegisteredTool("sh") {
		t.Fatal("open registry")
	}
}
