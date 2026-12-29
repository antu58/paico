package main

import (
	"context"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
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
		name, nameErr := host.BackgroundCommand(ctx, "/usr/bin/sw_vers", "-productName").Output()
		number, numberErr := host.BackgroundCommand(ctx, "/usr/bin/sw_vers", "-productVersion").Output()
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
		if data, err := host.BackgroundCommand(ctx, "cmd.exe", "/d", "/c", "ver").Output(); err == nil {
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

// Refresh on every registration, including reconnects of a long-lived runner.
func registrationName(ctx context.Context, c config) string {
	if runtime.GOOS != "darwin" || c.DeviceType != "desktop" {
		return c.Name
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return macComputerName(func(key string) string {
		out, err := host.BackgroundCommand(ctx, "/usr/sbin/scutil", "--get", key).Output()
		if err != nil {
			return ""
		}
		return string(out)
	})
}

func macComputerName(read func(string) string) string {
	for _, key := range []string{"ComputerName", "LocalHostName"} {
		name := strings.TrimSpace(read(key))
		label, _, _ := strings.Cut(strings.ToLower(name), ".")
		if label != "" && label != "bogon" && label != "localhost" {
			return name
		}
	}
	return "Mac"
}
