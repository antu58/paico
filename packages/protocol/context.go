package protocol

import (
	"iter"
	"unicode/utf8"
)

const (
	TurnContext             = "turn.context"
	ContextSelectOrigin     = "context_select"
	MaxContextBytes         = 4 << 20
	CodeHostContextCapacity = "HOST_CONTEXT_CAPACITY"
)

func IsolatedQuestion(origin string) bool {
	return origin == SessionTitleOrigin || origin == ContextSelectOrigin
}

type TurnContextPayload struct {
	Offset int    `json:"offset"`
	Total  int    `json:"total"`
	Text   string `json:"text"`
}

// Input is already JSON encoded. A second pass can double quotes and
// backslashes. Leave room for the envelope and never split a code point.
func ContextParts(body []byte) iter.Seq[TurnContextPayload] {
	return func(yield func(TurnContextPayload) bool) {
		for start := 0; start < len(body); {
			end := min(start+(120<<10), len(body))
			for end < len(body) && !utf8.RuneStart(body[end]) {
				end--
			}
			if !yield(TurnContextPayload{Offset: start, Total: len(body), Text: string(body[start:end])}) {
				return
			}
			start = end
		}
	}
}

// ContextTokens estimates prompt occupancy for planning, never for billing.
func ContextTokens(raw []byte) int {
	// Approximate three ASCII bytes or one CJK character per token. Escaped
	// syntax and dense punctuation (logs, code) are more expensive than prose.
	units := len(raw)
	for _, b := range raw {
		if b < 128 && b != ' ' && !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9') {
			units++
		}
	}
	return (units + 2) / 3
}
