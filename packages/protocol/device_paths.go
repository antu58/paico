package protocol

import (
	"slices"
	"strings"
)

// ManagedJobsDir is the execution path; resource cards retain the /jobs namespace.
const ManagedJobsDir = "/tenant/jobs"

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
