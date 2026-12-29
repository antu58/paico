package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuntimeReconnect(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "中文 Downloads", "PaiCo resources")
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0700); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "calls")
	// The test endpoint always refuses the socket. Reconnects must not run the
	// packaged Node entry and its web worker over and over.
	for name, code := range map[string]string{
		"host.mjs":        `if(process.argv[2]!=="--check")process.exit(1);record("host");`,
		"web/managed.mjs": `record("web");process.stdout.write('{"ok":true}');`,
	} {
		writeAgentFixture(t, dir, name, `import fs from "node:fs";function record(s){fs.appendFileSync(new URL("`+strings.Repeat("../", strings.Count(name, "/"))+`calls",import.meta.url),s+"\n")};`+code, 0600)
	}
	c := config{DeviceType: "desktop", Server: "http://127.0.0.1:1", UserID: strings.Repeat("a", 32), NodeID: "desk", StateDir: t.TempDir(), HostNode: node, HostModule: filepath.Join(dir, "host.mjs")}
	c.toolbox = newToolbox(c.StateDir)
	samples := &nodeTelemetry{}
	for range 3 {
		if err := connectWithTokens(t.Context(), c, newTokenSource("fixture"), samples, idleLoad); err == nil {
			t.Fatal("unexpected connection")
		}
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != "host\nweb\n" {
		t.Fatalf("runtime checks: %q %v", got, err)
	}
	// A replaced or broken module must not inherit the former proof.
	writeAgentFixture(t, dir, "host.mjs", `import fs from "node:fs";fs.appendFileSync(new URL("calls",import.meta.url),"failed\n");process.exit(1);`, 0600)
	for range 2 {
		next := c
		if samples.runtime.prepare(t.Context(), &next) || next.HostModule != "" || next.web != nil {
			t.Fatal("failed adapter advertised chat")
		}
	}
	if got, err := os.ReadFile(log); err != nil || string(got) != "host\nweb\nfailed\n" {
		t.Fatalf("missing failure cooldown: %q %v", got, err)
	}
}
