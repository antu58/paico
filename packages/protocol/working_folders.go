package protocol

import (
	"path"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	GrantFolders       = "grant_working_folders"
	GrantFoldersResult = "grant_working_folders_result"
)

type FolderGrant struct {
	Paths     []string  `json:"paths"`
	ExpiresAt time.Time `json:"expires_at"`
}

type FolderGrantResult struct {
	Added      []string `json:"added,omitempty"`
	FailedPath string   `json:"failed_path,omitempty"`
}

// Expand only a leading home alias, never on the Core's own filesystem.
func ExpandDeviceHome(raw, home string) string {
	if home == "" || raw != "~" && !strings.HasPrefix(raw, "~/") && !strings.HasPrefix(raw, `~\`) {
		return raw
	}
	if strings.HasPrefix(home, "/") {
		if strings.HasPrefix(raw, `~\`) {
			return raw
		}
		return home + raw[1:]
	}
	return home + strings.ReplaceAll(raw[1:], "/", `\`)
}

func ProtectedTaskPath(path string) bool {
	normalized := strings.ToLower(path)
	parts := strings.Split(normalized, "/")
	for _, part := range parts {
		switch strings.TrimRight(part, " .") {
		case ".git", ".ssh", ".aws", ".gnupg", ".azure", ".kube", ".docker", ".cargo", ".gem", ".config", ".pi", ".codex", ".claude", ".gemini", ".kimi-code", ".qwen", ".opencode", ".antigravity", ".password-store":
			return true
		}
	}
	normalized = "/" + strings.Join(parts, "/") + "/"
	for _, protected := range []string{"/.config/gh/", "/.config/gcloud/", "/library/keychains/", "/.local/share/keyrings/"} {
		if strings.Contains(normalized, protected) {
			return true
		}
	}
	return false
}
func BlockedFolder(root string) bool {
	lower := "/" + strings.Trim(strings.ToLower(root), "/") + "/"
	for _, prefix := range []string{"/system/", "/library/", "/applications/", "/bin/", "/sbin/", "/dev/", "/etc/", "/usr/", "/proc/", "/sys/", "/boot/", "/root/", "/run/", "/private/etc/", "/private/var/db/", "/private/var/root/", "/var/lib/", "/windows/", "/program files/", "/program files (x86)/", "/programdata/"} {
		if strings.HasPrefix(lower, prefix) {
			return true
		}
	}
	return strings.Contains(lower, "/library/application support/") || slices.Contains([]string{"/private/", "/var/", "/private/var/", "/tmp/", "/private/tmp/", "/volumes/", "/users/", "/home/"}, lower) || strings.Contains(lower, "/appdata/")
}

// Validate the target's syntax, independent of the Core host OS. The runner
// additionally checks native absolute paths, identity, state and permissions.
func GrantPaths(paths []string) []string {
	if len(paths) < 1 || len(paths) > 20 {
		return nil
	}
	var out []string
	for _, raw := range paths {
		if len(raw) > 2048 || strings.TrimSpace(raw) != raw || strings.IndexFunc(raw, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
		}) >= 0 {
			return nil
		}
		drive := ""
		if len(raw) > 2 && raw[1] == ':' && (raw[0] >= 'a' && raw[0] <= 'z' || raw[0] >= 'A' && raw[0] <= 'Z') {
			drive, raw = strings.ToUpper(raw[:2]), strings.ReplaceAll(raw[2:], `\`, "/")
		}
		if !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, `\:`) {
			return nil
		}
		for _, part := range strings.Split(raw, "/") {
			if part == ".." || drive != "" && part != "." && strings.TrimRight(part, " .") != part {
				return nil
			}
		}
		root := path.Clean(raw)
		parts := strings.Split(strings.ToLower(root[1:]), "/")
		if root == "/" || BlockedFolder(root) || ProtectedTaskPath(root) ||
			(parts[0] == "users" || parts[0] == "home") && (len(parts) <= 2 || parts[2] == "library") {
			return nil
		}
		if drive != "" {
			root = drive + strings.ReplaceAll(root, "/", `\`)
		}
		if !slices.Contains(out, root) {
			out = append(out, root)
		}
	}
	return out
}
