package protocol

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const MaxPersonaBytes = 8192

var credential = regexp.MustCompile(`(?i)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----|\b(?:sk-|github_pat_|gh[pousr]_|AIza|xox[baprs]-)[a-z0-9_.-]{8,}|\bbearer\s+[a-z0-9._~+/=-]{12,}|(?:token|secret|api[_-]?key|password|密钥|密码)\s*["']?\s*[:=：]\s*["']?[a-z0-9_.~+/=-]{16,}|\[redacted\]|~/\.ssh/|/user-cli-homes/|/secrets/`)

func SafeEvidence(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && !credential.MatchString(s)
}

func (v PaiSetupOutput) Valid() bool {
	for _, s := range []string{v.Soul, v.DescriptionZH, v.DescriptionEN} {
		if strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
			return false
		}
	}
	return len(v.Soul) <= MaxPersonaBytes && len([]rune(v.DescriptionZH)) <= 120 && len([]rune(v.DescriptionEN)) <= 120 && len(v.Skills)+len(v.MCP) <= 16
}
