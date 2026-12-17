package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Match the complete marker before the legacy "secret:..." heuristic.
const maskPattern = `\[REDACTED_SECRET:[a-zA-Z0-9_.-]{1,64}\]`

var secretMask = regexp.MustCompile(maskPattern)
var percentTriplet = regexp.MustCompile(`%[0-9A-F]{2}`)

// JavaScript encodeURIComponent leaves these characters unescaped.
var componentEscape = strings.NewReplacer("%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*")

func maskedField(field string) string {
	if masks := secretMask.FindAllString(field, -1); len(masks) != 0 {
		return strings.Join(masks, " ")
	}
	return "[redacted]"
}

// One immutable matcher per process. All streams, including the decoded report
// pass, share these bytes, never a global list or a persisted worker manifest.
type secretPattern struct{ value, mask []byte }
type secretMatcher struct {
	patterns map[[6]byte][]secretPattern
	longest  int
}

func newSecretMatcher(items []protocol.Credential) *secretMatcher {
	m := &secretMatcher{patterns: make(map[[6]byte][]secretPattern)}
	for _, c := range items {
		mask := []byte("[REDACTED_SECRET:" + c.Handle + "]")
		add := func(v string) {
			if len(v) < 6 {
				return
			}
			key := [6]byte([]byte(v[:6]))
			for _, p := range m.patterns[key] {
				if string(p.value) == v {
					return
				}
			}
			m.patterns[key] = append(m.patterns[key], secretPattern{[]byte(v), mask})
			m.longest = max(m.longest, len(v))
		}
		v := string(c.Value)
		lf := strings.ReplaceAll(v, "\r\n", "\n")
		seen := map[string]bool{}
		for _, form := range []string{v, lf, strings.TrimSpace(lf), strings.ReplaceAll(lf, "\n", "\r\n"), strings.ReplaceAll(lf, "\n", ""), strings.ReplaceAll(lf, "\n", "\\n")} {
			if len(form) < 6 || seen[form] {
				continue
			}
			seen[form] = true
			add(form)
			escaped, _ := json.Marshal(form)
			add(string(escaped[1 : len(escaped)-1]))
			clear(escaped)
			query := url.QueryEscape(form)
			percent := strings.ReplaceAll(query, "+", "%20")
			for _, encoded := range []string{query, url.PathEscape(form), percent, componentEscape.Replace(percent)} {
				add(encoded)
				add(percentTriplet.ReplaceAllStringFunc(encoded, strings.ToLower))
			}
			for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
				encoded := encoding.EncodeToString([]byte(form))
				add(encoded)
				if encoding == base64.StdEncoding {
					for _, width := range []int{64, 76} {
						var lines []string
						for rest := encoded; rest != ""; {
							n := min(width, len(rest))
							lines = append(lines, rest[:n])
							rest = rest[n:]
						}
						add(strings.Join(lines, "\n"))
						add(strings.Join(lines, "\r\n"))
					}
				}
			}
		}
		// Also protect individual lines when a CLI splits a file across log events.
		for _, line := range strings.Split(lf, "\n") {
			add(strings.TrimSpace(line))
		}
	}
	for _, group := range m.patterns {
		slices.SortStableFunc(group, func(a, b secretPattern) int { return len(b.value) - len(a.value) })
	}
	return m
}

func (m *secretMatcher) clear() {
	for _, group := range m.patterns {
		for _, p := range group {
			clear(p.value)
		}
	}
	clear(m.patterns)
	m.patterns = nil
}
func (m *secretMatcher) redact(s string) string {
	if m == nil {
		return s
	}
	var out bytes.Buffer
	b := []byte(s)
	defer clear(b)
	_, _ = m.emit(&out, b, len(b))
	return out.String()
}

// Emit matches whose start is before limit. A match may consume the overlap
// too. Never pass a prefix of a still-possible match to the next writer.
func (m *secretMatcher) emit(dst io.Writer, b []byte, limit int) (int, error) {
	start := 0
	// Index by the shortest legal prefix. Avoid a full rescan of a long
	// report for every variant and each line of a multiline key.
	for pos := 0; pos < limit && pos+6 <= len(b); {
		group := m.patterns[[6]byte(b[pos:])]
		var hit *secretPattern
		for k := range group {
			if bytes.HasPrefix(b[pos:], group[k].value) {
				hit = &group[k]
				break
			}
		}
		if hit == nil {
			pos++
			continue
		}
		if start < pos {
			if _, err := dst.Write(b[start:pos]); err != nil {
				return start, err
			}
		}
		if _, err := dst.Write(hit.mask); err != nil {
			return start, err
		}
		pos += len(hit.value)
		start = pos
	}
	if start < limit {
		_, err := dst.Write(b[start:limit])
		return limit, err
	}
	return start, nil
}

type secretStream struct {
	matcher *secretMatcher
	dst     io.Writer
	pending []byte
}

func (s *secretStream) Write(p []byte) (int, error) {
	s.pending = append(s.pending, p...)
	if limit := len(s.pending) - s.matcher.longest + 1; limit > 0 {
		n, err := s.matcher.emit(s.dst, s.pending, limit)
		if err != nil {
			return 0, err
		}
		left := copy(s.pending, s.pending[n:])
		clear(s.pending[left:])
		s.pending = s.pending[:left]
	}
	return len(p), nil
}
func (s *secretStream) finish() error {
	_, err := s.matcher.emit(s.dst, s.pending, len(s.pending))
	clear(s.pending)
	s.pending = nil
	return err
}
