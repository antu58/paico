package main

import (
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

const redactedCloudPath = "[redacted-path]"

// A nil boundary deliberately preserves the physical device's real paths.
// A turn takes an immutable snapshot before stdout and stderr start.
type cloudPathBoundary struct {
	roots []cloudPathRoot
	work  string
}

type cloudPathRoot struct {
	path string
	work bool
}

func newCloudPathBoundary(c config, w sharedWorkspace, additional ...string) *cloudPathBoundary {
	if c.shared == nil {
		return nil
	}
	b := &cloudPathBoundary{work: w.work}
	seen := map[string]bool{}
	add := func(root string, work bool) {
		if !filepath.IsAbs(root) {
			return
		}
		paths := []string{root}
		if resolved, err := filepath.EvalSymlinks(root); err == nil {
			paths = append(paths, resolved)
		}
		for _, p := range paths {
			p = filepath.ToSlash(filepath.Clean(p))
			if !strings.HasPrefix(p, "/") || p == "/" {
				continue
			}
			for _, spelling := range []string{p, (&url.URL{Path: p}).EscapedPath()} {
				if !seen[spelling] {
					seen[spelling] = true
					b.roots = append(b.roots, cloudPathRoot{spelling, work})
				}
			}
		}
	}
	add(w.work, true)
	add(w.saved, true)
	add(containerWork, true)
	if box := c.shared.box; box != nil {
		add(box.manager.workers.host, false)
		add(box.manager.agents.host, false)
	}
	internal := []string{
		c.StateDir, c.shared.root, filepath.Dir(c.shared.root), os.Getenv("HOME"),
		filepath.Join(os.TempDir(), "skiff-worker-turns"), "/tmp/skiff-worker-turns",
		"/data/cloud-agents", "/data/cloud-workspaces", "/data/worker-workspaces",
		"/opt/skiff", "/usr/local/bin/skiff-sandbox", "/Volumes", "/tmp", "/data/user-tool-home", "/data/user-cli-homes", "/data/user-tool-homes",
		"/proc", "/sys", "/dev", "/etc", "/usr", "/bin", "/sbin", "/lib", "/lib64",
		"/var", "/run", "/root", "/home",
	}
	for _, p := range append(internal, additional...) {
		add(p, false)
	}
	slices.SortFunc(b.roots, func(a, b cloudPathRoot) int { return len(b.path) - len(a.path) })
	return b
}

// A filename can contain punctuation; these common filename characters are
// not separators. An ending period is handled separately as prose punctuation.
func cloudPathDelimiter(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.IsPunct(r) && !strings.ContainsRune("._-@", r) || strings.ContainsRune("`<>|", r)
}

func cloudPathEnds(s string) bool {
	if s == "" {
		return true
	}
	if s[0] == '.' {
		s = strings.TrimLeft(s, ".")
		if s == "" {
			return true
		}
	}
	r, _ := utf8.DecodeRuneInString(s)
	return r != '/' && cloudPathDelimiter(r)
}

// Return the end of the path token, not the end of the surrounding sentence.
// Quotes keep spaces and punctuation inside the token (including Go/JSON
// quoted error paths). A missing closer falls back to the unquoted form.
func cloudPathTokenEnd(text string, start, suffix int) int {
	if start > 0 && strings.ContainsRune("'\"`", rune(text[start-1])) {
		quote := text[start-1]
		if end := strings.IndexAny(text[suffix:], string(quote)+"\r\n"); end >= 0 && text[suffix+end] == quote {
			return suffix + end
		}
	}
	for i, r := range text[suffix:] {
		if r != '/' && cloudPathDelimiter(r) {
			return suffix + i
		}
		if r == '.' && text[suffix+i-1] != '/' && text[suffix+i-1] != '.' && cloudPathEnds(text[suffix+i:]) {
			return suffix + i
		}
	}
	return len(text)
}

func cloudPathStarts(text string, start int) bool {
	if start == 0 {
		return true
	}
	prev, _ := utf8.DecodeLastRuneInString(text[:start])
	return prev != '/' && (cloudPathDelimiter(prev) || unicode.IsSymbol(prev) || unicode.Is(unicode.Han, prev))
}

// match searches the original text only. Substitutions are never rescanned:
// a real file in the workspace named e.g. opt/skiff/a must stay /opt/skiff/a.
func (b *cloudPathBoundary) match(text string, from int) (start, end int, replacement string, found bool) {
	for from < len(text) {
		i := strings.IndexByte(text[from:], '/')
		if i < 0 {
			break
		}
		i += from
		start = i
		// Match at the last slash but consume the entire absolute prefix.
		// Otherwise //tmp/... bypasses redaction and file:////... leaks it.
		for i+1 < len(text) && text[i+1] == '/' {
			i++
		}
		from = i + 1
		const local = "file://localhost"
		switch {
		case i-start >= 2 && start >= len("file:") && strings.EqualFold(text[start-len("file:"):start], "file:"):
			start -= len("file:")
		case start >= len(local) && strings.EqualFold(text[start-len(local):start], local):
			start -= len(local)
		}
		if !cloudPathStarts(text, start) {
			continue
		}
		for _, root := range b.roots {
			if !strings.HasPrefix(text[i:], root.path) {
				continue
			}
			next := i + len(root.path)
			suffix := text[next:]
			if !strings.HasPrefix(suffix, "/") && !cloudPathEnds(suffix) {
				continue
			}
			if !strings.HasPrefix(suffix, "/") {
				if root.work {
					return start, next, "/", true
				}
				return start, next, redactedCloudPath, true
			}
			end = cloudPathTokenEnd(text, start, next)
			if !root.work {
				return start, end, redactedCloudPath, true
			}
			// Use one slash from the original suffix, never part of the
			// workspace name or the first component of the relative path.
			for next+1 < end && text[next+1] == '/' {
				next++
			}
			rel := text[next:end]
			if slices.Contains(strings.Split(rel, "/"), "..") {
				// Do not turn a path traversing out of the workspace into a
				// supposed location inside it.
				return start, end, redactedCloudPath, true
			}
			// Replace only the workspace prefix and its slash. The suffix
			// also supplies the full displayed path for permission cards.
			return start, next + 1, rel, true
		}
		if strings.HasPrefix(text[i:], "/tmp/skiff-") || strings.HasPrefix(text[i:], "/data/cloud-") || strings.HasPrefix(text[i:], "/data/bot-workspaces") {
			return start, cloudPathTokenEnd(text, start, i+1), redactedCloudPath, true
		}
	}
	return 0, 0, "", false
}

func (b *cloudPathBoundary) clean(text string) string {
	if b == nil {
		return text
	}
	// The protocol drops NUL before display. Match the same spelling here
	// so removing a NUL later cannot reassemble a private path.
	text = strings.ReplaceAll(text, "\x00", "")
	var out strings.Builder
	for cursor := 0; ; {
		start, end, replacement, found := b.match(text, cursor)
		if !found {
			if cursor == 0 {
				return text
			}
			out.WriteString(text[cursor:])
			return out.String()
		}
		out.WriteString(text[cursor:start])
		if strings.HasPrefix(replacement, "/") {
			replacement = "/"
		}
		out.WriteString(replacement)
		cursor = end
	}
}

var summaryDirectory = regexp.MustCompile(`/[\p{L}\p{N}_-]+/`)

// A model can already emit a virtual path with a stray fragment of the
// first folder (e.g. /r/r812/file). Never strip a real folder, guess from
// spelling alone, or resolve model-provided names outside the workspace.
func (b *cloudPathBoundary) repairSummaryPaths(text string) string {
	if b == nil || b.work == "" {
		return text
	}
	var root *os.Root
	var out strings.Builder
	cursor := 0
	for _, match := range summaryDirectory.FindAllStringIndex(text, 32) {
		start, next := match[0], match[1]
		if !cloudPathStarts(text, start) {
			continue
		}
		fragment := text[start+1 : next-1]
		if !strings.HasPrefix(text[next:], fragment) {
			continue
		}
		end := cloudPathTokenEnd(text, start, next)
		rel := text[next:end]
		dir, _, nested := strings.Cut(rel, "/")
		if !nested || len(dir) <= len(fragment) || !fs.ValidPath(rel) {
			continue
		}
		if root == nil {
			var err error
			root, err = os.OpenRoot(b.work)
			if err != nil {
				return text
			}
			defer root.Close()
		}
		if _, err := root.Lstat(fragment); !os.IsNotExist(err) {
			continue
		}
		if info, err := root.Lstat(rel); err == nil && info.Mode().IsRegular() {
			out.WriteString(text[cursor:start])
			cursor = next - 1
		}
	}
	if cursor == 0 {
		return text
	}
	out.WriteString(text[cursor:])
	return out.String()
}

func (b *cloudPathBoundary) cleanDecisionHistory(history []protocol.WorkerDecisionPayload) []protocol.WorkerDecisionPayload {
	if b == nil {
		return history
	}
	clean := slices.Clone(history)
	for i := range clean {
		decision := &clean[i]
		decision.QuestionTitle = b.clean(decision.QuestionTitle)
		decision.QuestionSummary = b.clean(decision.QuestionSummary)
		decision.OptionLabel = b.clean(decision.OptionLabel)
		decision.Guidance = b.clean(decision.Guidance)
		decision.CustomInput = b.clean(decision.CustomInput)
	}
	return clean
}

func (b *cloudPathBoundary) permissionQuestion(diagnostic, fallback string) *protocol.WorkerQuestionPayload {
	if b == nil {
		return permissionQuestion(diagnostic, fallback)
	}
	lines := permissionErrorLines(strings.ReplaceAll(diagnostic, "\x00", ""))
	if len(lines) == 0 {
		return nil
	}
	blocked := ""
	for _, line := range lines {
		if _, _, path, ok := b.match(line, 0); ok {
			blocked = path
			break
		}
	}
	summary := "操作触发了受限路径或缺少所需权限。"
	if blocked != "" && blocked != "/" && blocked != redactedCloudPath {
		summary = "云电脑执行器无法访问 " + blocked + "。"
	}
	return &protocol.WorkerQuestionPayload{
		Kind: "permission", Title: "云电脑访问受限", Summary: summary, BlockedPath: blocked,
		Guide:   "请检查工作目录中的目标位置，再重试。",
		Options: []protocol.WorkerOption{{ID: "retry", Label: "重试执行", Style: "primary"}, {ID: "cancel", Label: "取消任务", Style: "danger"}},
	}
}
