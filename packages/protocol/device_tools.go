package protocol

import (
	"regexp"
	"time"
)

const (
	ToolLoginStart  = "tool_login_start"
	ToolLoginStatus = "tool_login_status"
	ToolLoginCancel = "tool_login_cancel"
	ToolManage      = "tool_manage"
	ToolLogout      = "tool_logout"
	ToolResult      = "tool_result"
	ToolNetwork     = "DEVICE_TOOL_NETWORK"
	ToolRateLimit   = "DEVICE_TOOL_RATE_LIMIT"
	ToolAuth        = "DEVICE_TOOL_AUTH"
	ToolNoCode      = "DEVICE_TOOL_NO_CODE"
	ToolLoginFailed = "DEVICE_TOOL_LOGIN_FAILED"
	GitHubDeviceURL = "https://github.com/login/device"
)

// DeviceTool is the entire persistent/public projection. Login challenges
// travel separately, only over an owner-bound request/response channel.
type DeviceTool struct {
	ID                  string `json:"id"`
	Name                string `json:"name"`
	Manageable          bool   `json:"manageable,omitempty"`
	Installed           bool   `json:"installed"`
	LoggedIn            bool   `json:"logged_in"`
	Status              string `json:"status"`
	AccountLabel        string `json:"account_label"`
	AccountSource       string `json:"account_source"`
	Version             string `json:"version,omitempty"`
	SupportsRemoteLogin bool   `json:"supports_remote_login"`
	LoginFlow           string `json:"login_flow"`
}

type DeviceToolLogin struct {
	SessionID string       `json:"session_id"`
	NodeID    string       `json:"node_id"`
	Tool      string       `json:"tool"`
	Status    string       `json:"status"`
	Flow      string       `json:"flow"`
	ErrorCode string       `json:"error_code,omitempty"`
	AuthURL   string       `json:"auth_url,omitempty"`
	UserCode  string       `json:"user_code,omitempty"`
	ExpiresAt time.Time    `json:"expires_at"`
	Tools     []DeviceTool `json:"tools,omitempty"`
}

var (
	githubAccount = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,37}[a-zA-Z0-9])?$`)
	toolVersion   = regexp.MustCompile(`^\d{1,5}\.\d{1,5}\.\d{1,5}$`)
	githubCode    = regexp.MustCompile(`^[A-Z0-9]{4}-[A-Z0-9]{4}$`)
)

func ValidGitHubAccount(name string) bool { return githubAccount.MatchString(name) }

// Registry entries (not untrusted device strings) determine presentation,
// flow and the exact allowed browser destination.
var deviceTools = []DeviceTool{{ID: "github", Name: "GitHub", LoginFlow: "device_code"}}

func RegisteredTool(id string) bool {
	for _, t := range deviceTools {
		if t.ID == id {
			return true
		}
	}
	return false
}

func ValidToolChallenge(id, url, code string) bool {
	return id == "github" && url == GitHubDeviceURL && githubCode.MatchString(code)
}

func PublicTools(reported []DeviceTool, online bool) []DeviceTool {
	out := make([]DeviceTool, 0, len(deviceTools))
	for _, t := range deviceTools {
		t.Status = "not_installed"
		for _, r := range reported {
			if r.ID != t.ID {
				continue
			}
			t.Manageable = r.Manageable
			if !r.Installed {
				if r.Manageable && (r.Status == "installing" || r.Status == "install_failed") {
					t.Status = r.Status
				}
				break
			}
			t.Installed, t.SupportsRemoteLogin, t.Status = true, online, "logged_out"
			if toolVersion.MatchString(r.Version) {
				t.Version = r.Version
			}
			if t.ID == "github" && r.LoggedIn && ValidGitHubAccount(r.AccountLabel) && (r.AccountSource == "gh" || r.AccountSource == "git") {
				t.LoggedIn, t.Status, t.AccountLabel, t.AccountSource = true, "logged_in", r.AccountLabel, r.AccountSource
			}
			break
		}
		out = append(out, t)
	}
	return out
}
