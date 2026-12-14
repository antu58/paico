package main

import (
	"os"
	"slices"
	"strings"
	"unicode"
)

var proxyEnvKeys = []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"}

func validProxyEnv(key, value string) bool {
	return slices.Contains(proxyEnvKeys, key) && strings.TrimSpace(value) != "" && !strings.ContainsAny(value, "\x00\r\n")
}

func processProxyEnv() []string {
	var env []string
	for _, key := range proxyEnvKeys {
		if value := os.Getenv(key); validProxyEnv(key, value) {
			env = append(env, key+"="+value)
		}
	}
	return env
}

// Shared commands and Git inherit process essentials, not the supervisor's credentials.
func localProcessEnv(base []string) []string {
	out := []string{}
	for _, value := range base {
		key, v, ok := strings.Cut(value, "=")
		if !ok {
			continue
		}
		switch key {
		case "PATH", "HOME", "USER", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "COMSPEC", "PATHEXT", "APPDATA", "LOCALAPPDATA", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "TERM":
			out = append(out, value)
		default:
			if validProxyEnv(key, v) {
				out = append(out, value)
			}
		}
	}
	return out
}

func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if !strings.HasPrefix(item, key+"=") {
			out = append(out, item)
		}
	}
	return append(out, key+"="+value)
}

func validModelArg(model string) bool {
	return len(model) <= 200 && !strings.HasPrefix(model, "-") && strings.IndexFunc(model, unicode.IsControl) == -1
}

func validThinking(thinking string) bool {
	switch thinking {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func codexThinking(thinking string) string {
	switch thinking {
	case "off":
		return "none"
	case "max":
		return "xhigh"
	case "minimal", "low", "medium", "high", "xhigh":
		return thinking
	default:
		return ""
	}
}
