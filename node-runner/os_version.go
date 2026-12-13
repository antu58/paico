package main

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

var cachedOSVersion = sync.OnceValue(detectOSVersion)
var windowsVersion = regexp.MustCompile(`\d+(?:\.\d+){2,}`)

func detectOSVersion() string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var platform, version string
	switch runtime.GOOS {
	case "darwin":
		platform = "macOS"
		name, nameErr := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productName").Output()
		number, numberErr := exec.CommandContext(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
		if nameErr == nil && numberErr == nil {
			n, v := protocol.CleanOSVersion(string(name)), protocol.CleanOSVersion(string(number))
			if n != "" && v != "" {
				version = n + " " + v
			}
		}
	case "linux":
		platform = "Linux"
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			version = parseOSRelease(string(data))
		}
	case "windows":
		platform = "Windows"
		if data, err := exec.CommandContext(ctx, "cmd.exe", "/c", "ver").Output(); err == nil {
			if number := windowsVersion.FindString(string(data)); number != "" {
				version = platform + " " + number
			}
		}
	default:
		platform = runtime.GOOS
	}
	if version = protocol.CleanOSVersion(version); version != "" {
		return version
	}
	return platform + " (" + runtime.GOARCH + ")"
}

// os-release uses shell-style quoted assignments, not executable shell code.
func parseOSRelease(data string) string {
	for line := range strings.SplitSeq(data, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || key != "PRETTY_NAME" {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 {
			switch {
			case value[0] == '"' && value[len(value)-1] == '"':
				value = strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\$`, `$`, "\\\x60", "\x60").Replace(value[1 : len(value)-1])
			case value[0] == '\'' && value[len(value)-1] == '\'':
				value = value[1 : len(value)-1]
			}
		}
		return protocol.CleanOSVersion(value)
	}
	return ""
}
