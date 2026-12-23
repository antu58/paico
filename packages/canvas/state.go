// Package canvas reduces untrusted artifacts to bounded data, never web content.
package canvas

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Object preserves values verbatim for size checks. encoding/json otherwise
// silently replaces earlier keys, even when the spellings use different escapes.
func Object(raw []byte) map[string]json.RawMessage {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, _ := d.Token(); t != json.Delim('{') {
		return nil
	}
	out := map[string]json.RawMessage{}
	for d.More() {
		t, _ := d.Token()
		key := t.(string)
		var v json.RawMessage
		if out[key] != nil || d.Decode(&v) != nil {
			return nil
		}
		out[key] = v
	}
	return out
}

var keyPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

func validKey(key string) bool {
	switch strings.ToLower(key) {
	case "constructor", "prototype", "password", "passcode", "secret", "token", "credential":
		return false
	}
	return keyPattern.MatchString(key)
}

// State returns deterministic JSON for idempotency and storage. Bound both
// the original client bytes (at ingress) and the normalized representation.
func State(raw json.RawMessage) string {
	remaining := 128
	var valid func(json.RawMessage, int) bool
	valid = func(b json.RawMessage, depth int) bool {
		remaining--
		if remaining < 0 || depth > 6 && (b[0] == '{' || b[0] == '[') {
			return false
		}
		switch b[0] {
		case '{':
			obj := Object(b)
			for key, child := range obj {
				if !validKey(key) || !valid(child, depth+1) {
					return false
				}
			}
			return obj != nil
		case '[':
			var items []json.RawMessage
			if json.Unmarshal(b, &items) != nil {
				return false
			}
			for _, child := range items {
				if !valid(child, depth+1) {
					return false
				}
			}
			return true
		case '"':
			var s string
			return json.Unmarshal(b, &s) == nil && len(s) <= 512 && !strings.ContainsRune(s, 0)
		case 'n', 't', 'f':
			return true
		default:
			var n float64
			return json.Unmarshal(b, &n) == nil && math.Abs(n) <= 1<<53-1
		}
	}
	var value map[string]any
	if len(raw) == 0 || raw[0] != '{' || !valid(raw, 1) || json.Unmarshal(raw, &value) != nil {
		return ""
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	if e.Encode(value) != nil || out.Len()-1 > 4096 {
		return ""
	}
	return strings.TrimSuffix(out.String(), "\n")
}
