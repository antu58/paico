package protocol

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxPersonaBytes = 8192

// CredentialTokenPattern is shared with Core's outgoing text redactor.
const CredentialTokenPattern = `(?i)whsec_[a-f0-9]{32}|\b(?:(?:AKIA|ASIA)[a-z0-9]{16}\b|(?:sk|rk)_live_[a-z0-9]{16,}|(?:sk-|gh[pousr]_|AIza|ya29\.)[a-z0-9_.-]+|(?:github_pat_|xox[baprs]-)[a-z0-9_./+=-]+|eyJ[a-z0-9_.-]{8,})`

const CredentialFieldPattern = `(?i)(["']?(?:\b(?:(?:access|refresh|oauth)[ _-]?token|client[_-]?secret|(?:api|private)[ _-]?key|token|password|passwd|secret|authorization|cookie)\b|密码|密钥|令牌)["']?\s*[:=：]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&}]+)`

var credential = regexp.MustCompile(CredentialTokenPattern + "|" + CredentialFieldPattern +
	`|-----BEGIN [^-]*PRIVATE KEY-----|\bbearer\s+[^\s"',;]+|[a-z][a-z0-9+.-]*://[^\s/@]+:[^\s/@]+@` +
	`|(?:token|secret|api[_-]?key|password)\s*["']?\s*[:=：]\s*["']?[a-z0-9_.~+/=-]{16,}` +
	`|\[redacted\]|(?:^|[\s/\\])(?:\.ssh|\.gnupg|\.aws|\.kube|\.env(?:\.[^\s/\\]*)?|\.codex[/\\]auth\.json|\.claude[/\\]\.credentials\.json)(?:$|[\s/\\])|/user-cli-homes/|/data/(?:user-tool-homes|bot-workspaces)/|/secrets/`)

func SafeEvidence(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !credential.MatchString(s)
}

// A role template needs a name and independent context in this turn.
// Repeating the entire reply in three fields is not a profile.
func ValidPaiProfile(message, name, summary, persona string) bool {
	name, summary, persona = strings.TrimSpace(name), strings.TrimSpace(summary), strings.TrimSpace(persona)
	for _, s := range []string{name, summary, persona} {
		if utf8.RuneCountInString(s) < 2 || !strings.ContainsFunc(s, unicode.IsLetter) {
			return false
		}
	}
	return name != summary || name != persona || strings.ContainsFunc(strings.ReplaceAll(message, name, ""), unicode.IsLetter)
}

func (v PaiSetupOutput) Valid() bool {
	for _, s := range []string{v.Soul, v.DescriptionZH, v.DescriptionEN} {
		if strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return len(v.Soul) <= MaxPersonaBytes && len([]rune(v.DescriptionZH)) <= 120 && len([]rune(v.DescriptionEN)) <= 120 && len(v.Skills)+len(v.MCP) <= 16
}
