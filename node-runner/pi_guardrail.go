package main

import (
	_ "embed"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/antu58/skiff/packages/protocol"
)

//go:embed pi-guardrail-extension.ts
var piGuardrail []byte

func withEnv(env []string, key, value string) []string {
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if !strings.HasPrefix(item, key+"=") {
			out = append(out, item)
		}
	}
	return append(out, key+"="+value)
}

func preparePiGuardrail(c config, j protocol.Job, files []string, env []string) (string, []string, func(), error) {
	dir, err := os.MkdirTemp(c.StateDir, "pi-guardrail-")
	if err != nil {
		return "", nil, nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "pi-guardrail-extension.ts")
	if err := os.WriteFile(path, piGuardrail, 0400); err != nil {
		cleanup()
		return "", nil, nil, err
	}
	allowed := []string{}
	for i, f := range files {
		allowed = append(allowed, f)
		for _, ref := range j.Skills[i].References {
			allowed = append(allowed, filepath.Join(filepath.Dir(f), filepath.FromSlash(ref.Path)))
		}
	}
	raw, _ := json.Marshal(allowed)
	env = withEnv(env, "SKIFF_NODE_STATE_DIR", routerStateDir(c))
	env = withEnv(env, "SKIFF_WORKER_SKILLS", string(raw))
	return path, env, cleanup, nil
}
