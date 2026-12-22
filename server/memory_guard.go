package main

import (
	"regexp"
)

// High-confidence secrets and managed credential locations must never
// enter an index, revision, backup, or projected project note.
var privateMemoryContent = regexp.MustCompile(`(?i)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----|\b(?:AKIA|ASIA)[A-Z0-9]{16}\b|\bAIza[A-Za-z0-9_-]{35}\b|\b(?:sk|rk)_live_[A-Za-z0-9]{16,}|\b(?:postgres(?:ql)?|mysql|redis|https?)://[^\s/:@]+:[^\s/@]{6,}@|\b(?:github_pat_|xox[baprs]-|Bearer[ \t]+)[A-Za-z0-9_./+=-]{12,}|["']?\b(?:access[_-]?token|refresh[_-]?token|client[_-]?secret|api[_-]?key|token|password|passwd|secret|authorization|cookie)\b["']?\s*[:=]\s*["']?[^\s,"';{}；，。]{10,}|(?:^|[\s/\\])(?:\.ssh|\.gnupg|\.aws|\.kube|\.env(?:\.[^\s/\\]*)?|\.codex[/\\]auth\.json|\.claude[/\\]\.credentials\.json)(?:$|[\s/\\])|/data/(?:user-cli-homes|user-tool-homes|bot-workspaces)/`)

func (a *app) checkMemoryContent(s string) {
	require(!privateMemoryContent.MatchString(s) && !collabSecretPattern.MatchString(s) && a.runtimeLiteralsText(s) == s, 400, "记忆不能包含明文凭据或受管路径")
}
