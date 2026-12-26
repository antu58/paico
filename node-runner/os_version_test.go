package main

import (
	"os/exec"
	"runtime"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestDetectOSVersion(t *testing.T) {
	got := detectOSVersion()
	if got == "" || got != protocol.CleanOSVersion(got) {
		t.Fatalf("invalid OS version %q", got)
	}
	if runtime.GOOS == "darwin" {
		name, err := exec.Command("/usr/bin/sw_vers", "-productName").Output()
		if err != nil {
			t.Fatal(err)
		}
		number, err := exec.Command("/usr/bin/sw_vers", "-productVersion").Output()
		if err != nil {
			t.Fatal(err)
		}
		if want := strings.TrimSpace(string(name)) + " " + strings.TrimSpace(string(number)); got != want {
			t.Fatalf("real OS version = %q, want %q", got, want)
		}
	}
	if first, second := cachedOSVersion(), cachedOSVersion(); first != got || first != second {
		t.Fatalf("cached OS version = %q, %q, want %q", first, second, got)
	}
	t.Logf("detected real OS version: %s", got)
}

func TestParseOSRelease(t *testing.T) {
	for _, tc := range []struct{ data, want string }{
		{"NAME=Ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\nVERSION_ID=\"24.04\"\n", "Ubuntu 24.04.1 LTS"},
		{"PRETTY_NAME='Debian GNU/Linux 12 (bookworm)'\r\n", "Debian GNU/Linux 12 (bookworm)"},
		{"# PRETTY_NAME=wrong\nPRETTY_NAME=Alpine\n", "Alpine"},
		{`PRETTY_NAME="Example \"Linux\" \\ \$"`, `Example "Linux" \ $`},
		{"NAME=Ubuntu", ""},
		{"PRETTY_NAME=\"\"", ""},
	} {
		if got := parseOSRelease(tc.data); got != tc.want {
			t.Errorf("parseOSRelease(%q) = %q, want %q", tc.data, got, tc.want)
		}
	}
}

func TestMacComputerName(t *testing.T) {
	for _, tc := range []struct{ computer, local, want string }{
		{" 工作室 Mac\n", "Studio", "工作室 Mac"},
		{"", "Studio", "Studio"},
		{"BOGON.local", "localhost", "Mac"},
		{"localhost.", "bogon", "Mac"},
	} {
		got := macComputerName(func(key string) string {
			if key == "ComputerName" {
				return tc.computer
			}
			return tc.local
		})
		if got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
	if runtime.GOOS == "darwin" {
		raw, err := exec.Command("/usr/sbin/scutil", "--get", "ComputerName").Output()
		want := strings.TrimSpace(string(raw))
		if err == nil && want != "" && macComputerName(func(string) string { return want }) == want {
			for _, old := range []string{"bogon", "localhost"} {
				if registrationName(t.Context(), config{DeviceType: "desktop", Name: old}) != want {
					t.Fatal("registration did not refresh the system computer name")
				}
			}
		}
	}
}
