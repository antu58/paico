package notification

import (
	"regexp"
	"strings"

	"github.com/rivo/uniseg"
)

var (
	previewMarks   = strings.NewReplacer("__", "", "~~", "", "*", "")
	previewLink    = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	previewPrefix  = regexp.MustCompile(`^(?:(?:[#>+*-]+|[0-9]+[.)])\s*)+`)
	privatePreview = regexp.MustCompile("(?i)`|" + `[<>{}/\\@=]|\p{Cc}|密码|口令|密钥|令牌|验证码|凭据|访问码|身份证|银行卡|动态码|PIN码|私钥|授权码|思考过程|工具输出|passphrase|password|passwd|secret|token|bearer|authorization|cookie|api[ _-]?key|(?:access|private|signing)[ _-]?key|reasoning|tool[ _-]?(result|output|call)|sk-|gh[pousr]_|[a-z0-9_-]{24}|[0-9]{6}`)
)

func notificationSummary(content string) string {
	for line := range strings.SplitSeq(content, "\n") {
		line = strings.TrimSpace(line)
		line = previewLink.ReplaceAllString(line, "$1")
		line = previewPrefix.ReplaceAllString(line, "")
		line = strings.Trim(previewMarks.Replace(line), "_")
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			continue
		}
		if privatePreview.MatchString(line) {
			return ""
		}
		// Reserve room for an ellipsis under both the display and transport limits.
		g := uniseg.NewGraphemes(line)
		count, runes, end := 0, 0, 0
		for g.Next() {
			count++
			runes += len(g.Runes())
			if count > 60 || runes > 100 {
				return line[:end] + "…"
			}
			if count < 60 && runes < 100 {
				_, end = g.Positions()
			}
		}
		return line
	}
	return ""
}
