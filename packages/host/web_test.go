package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestPiWebDiagnostic(t *testing.T) {
	p := filepath.Join(t.TempDir(), "mock")
	var seen string
	w := &WebTools{node: "/bin/sh", module: p, Observe: func(tool, op, class string) { seen = tool + "/" + op + "/" + class }}
	for _, tc := range []struct {
		raw, class string
		ok         bool
	}{
		{`{"ok":false,"code":"timeout"}`, "timeout", false},
		{`{"ok":true,"code":"issue","result":"body"}`, "issue", true},
		{`not json`, "runtime", false},
	} {
		if err := os.WriteFile(p, []byte("echo '"+tc.raw+"'"), 0600); err != nil {
			t.Fatal(err)
		}
		r := w.Call(t.Context(), protocol.ToolCallPayload{Tool: "fetch_content", OperationID: "op"})
		if seen != "fetch_content/op/"+tc.class || r.OK != tc.ok || r.OK && r.Code != "" || !r.OK && r.Code != "WEB_UNAVAILABLE" {
			t.Fatal(seen, r)
		}
	}
}
