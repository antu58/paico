package host

import (
	"bytes"
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// The pinned Node runtime is separate from the interactive Pi installation.
// A missing or broken plugin removes its contracts, never other chat engines.
type WebTools struct {
	node, module string
	env          []string
	tenant       bool
	Observe      func(tool, operation, class string)
}

// IsWebTool identifies public reads handled by the isolated plugin.
func IsWebTool(name string) bool { return name == "web_search" || name == "fetch_content" }

func OpenWebTools(ctx context.Context, node, module string, env []string, tenant bool) *WebTools {
	if !filepath.IsAbs(node) || !filepath.IsAbs(module) {
		return nil
	}
	w := &WebTools{node: node, module: module, env: append([]string{}, env...), tenant: tenant}
	if !w.Call(ctx, protocol.ToolCallPayload{}).OK {
		return nil
	}
	return w
}

func (w *WebTools) Call(ctx context.Context, v protocol.ToolCallPayload) protocol.ToolResultPayload {
	timeout := 100 * time.Second
	if v.Tool == "" {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, w.node, w.module)
	cmd.Dir = filepath.Dir(w.module)
	cmd.Env = w.env
	if w.tenant {
		cmd.Args = append(cmd.Args, "--tenant")
	}
	cmd.Stdin = bytes.NewReader(marshal(v))
	raw, err := cmd.Output()
	var out protocol.ToolResultPayload
	if err != nil || len(raw) > 128<<10 || json.Unmarshal(raw, &out) != nil {
		out = protocol.ToolResultPayload{Code: "runtime"}
		if ctx.Err() == context.DeadlineExceeded {
			out.Code = "timeout"
		}
	}
	if w.Observe != nil && IsWebTool(v.Tool) {
		w.Observe(v.Tool, v.OperationID, out.Code)
	}
	if !out.OK {
		return protocol.ToolResultPayload{Code: "WEB_UNAVAILABLE"}
	}
	out.Code = ""
	return out
}
