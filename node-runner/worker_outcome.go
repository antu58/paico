package main

import (
	"path/filepath"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

const (
	sandboxFailure  = "sandbox_failed"
	approvalFailure = "approval_required"
	writeFailure    = "write_failed"
)

// Consult diagnostics only after a failed operation. A warning on stderr,
// an example in documentation or a completed command is never a request.
func environmentFailure(diagnostic string) string {
	text := strings.ToLower(diagnostic)
	switch {
	case strings.Contains(text, "no permissions to create a new namespace"),
		strings.Contains(text, "bwrap failed"), strings.Contains(text, "bwrap eperm"),
		strings.Contains(text, "failed to start sandbox"):
		return sandboxFailure
	case strings.Contains(text, "approval request failed"), strings.Contains(text, "approval was denied"),
		strings.Contains(text, "tool use denied"), strings.Contains(text, "approval denied"),
		strings.Contains(text, "approval rejected"), strings.Contains(text, "interactive approval is unavailable"):
		return approvalFailure
	}
	return ""
}

func failedOperationCode(diagnostic string) string {
	if code := protocol.DiagnosticCode(diagnostic); code != "" {
		return code
	}
	if code := environmentFailure(diagnostic); code != "" {
		return code
	}
	return accessFailure(diagnostic)
}

// Only the event reader writes outcomes. Keep a fingerprint per failed
// operation so a successful retry of that operation clears exactly its fault.
type workerOutcome struct {
	cwd        string
	unresolved map[string]string
}

func (o *workerOutcome) tool(key, diagnostic string, failed bool) {
	if !failed {
		if o.unresolved != nil {
			delete(o.unresolved, hash([]byte("tool:"+key)))
		}
		return
	}
	if code := environmentFailure(diagnostic); code != "" {
		if o.unresolved == nil {
			o.unresolved = make(map[string]string)
		}
		o.unresolved[hash([]byte("tool:"+key))] = code
	}
}

func (o *workerOutcome) file(name, diagnostic string, success bool) {
	if !filepath.IsAbs(name) {
		name = filepath.Join(o.cwd, name)
	}
	key := hash([]byte("file:" + filepath.Clean(name)))
	if success {
		delete(o.unresolved, key)
		return
	}
	if o.unresolved == nil {
		o.unresolved = make(map[string]string)
	}
	code := environmentFailure(diagnostic)
	if code == "" {
		code = writeFailure
	}
	o.unresolved[key] = code
}

func (o *workerOutcome) failure() string {
	// Keep the diagnosis deterministic even if several operations failed.
	var code string
	for _, reason := range o.unresolved {
		if reason == sandboxFailure {
			return reason
		}
		if reason == approvalFailure || code == "" {
			code = reason
		}
	}
	return code
}
