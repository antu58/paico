package main

import (
	"path/filepath"
	"strings"
	"sync"
)

const (
	sandboxFailure  = "DEVICE_SANDBOX_FAILED"
	approvalFailure = "DEVICE_APPROVAL_REQUIRED"
	writeFailure    = "DEVICE_WRITE_FAILED"
)

var environmentFaults = []struct{ marker, reason string }{
	{"no permissions to create a new namespace", sandboxFailure},
	{"bwrap:", sandboxFailure},
	{"bwrap failed", sandboxFailure},
	{"bwrap eperm", sandboxFailure},
	{"failed to start sandbox", sandboxFailure},
	{"approval request failed", approvalFailure},
	{"approval was denied", approvalFailure},
	{"tool use denied", approvalFailure},
	{"approval denied", approvalFailure},
	{"approval rejected", approvalFailure},
	{"not supported in exec", approvalFailure},
	{"interactive approval is unavailable", approvalFailure},
}

func environmentFailure(text string) string {
	lower := strings.ToLower(text)
	for _, f := range environmentFaults {
		if strings.Contains(lower, f.marker) {
			return f.reason
		}
	}
	return ""
}

// stderr and JSONL arrive on separate pipes. Retain only fixed classifications
// and a partial *known marker*, never raw stderr, commands or credentials.
type workerOutcome struct {
	cwd            string
	mu             sync.Mutex
	prefix, stderr string
	tools          map[string]string
	files          map[string]string
}

func (o *workerOutcome) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	text := o.prefix + strings.ToLower(string(p))
	if reason := environmentFailure(text); reason != "" {
		o.stderr = reason
	}
	o.prefix = ""
	for _, f := range environmentFaults {
		for n := min(len(f.marker)-1, len(text)); n > len(o.prefix); n-- {
			if strings.HasSuffix(text, f.marker[:n]) {
				o.prefix = f.marker[:n]
				break
			}
		}
	}
	return len(p), nil
}

// Only a successful retry of the same operation can repair a tool failure.
// A successful read, status probe or turn.completed cannot repair a write.
func (o *workerOutcome) tool(key, diagnostic string, failed bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	key = hash([]byte(key))
	if !failed {
		if reason := o.tools[key]; reason != "" {
			delete(o.tools, key)
			if o.stderr == reason {
				o.stderr = ""
			}
		}
		return
	}
	if reason := environmentFailure(diagnostic); reason != "" {
		if o.tools == nil {
			o.tools = map[string]string{}
		}
		o.tools[key] = reason
	}
}

func (o *workerOutcome) file(name, diagnostic string, success bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !filepath.IsAbs(name) {
		name = filepath.Join(o.cwd, name)
	}
	key := hash([]byte(filepath.Clean(name)))
	if success {
		if reason := o.files[key]; reason != "" && (reason == o.stderr || reason == writeFailure && o.stderr == approvalFailure) {
			o.stderr = ""
		}
		delete(o.files, key)
		return
	}
	if o.files == nil {
		o.files = map[string]string{}
	}
	reason := environmentFailure(diagnostic)
	if reason == "" {
		reason = writeFailure
	}
	o.files[key] = reason
}

func (o *workerOutcome) failure() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stderr != "" {
		return o.stderr
	}
	for _, reason := range o.tools {
		return reason
	}
	for _, reason := range o.files {
		return reason
	}
	return ""
}
