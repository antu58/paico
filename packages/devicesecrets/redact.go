package devicesecrets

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

var percentTriplet = regexp.MustCompile(`%[0-9A-F]{2}`)

// JavaScript encodeURIComponent leaves these characters unescaped.
var componentEscape = strings.NewReplacer("%21", "!", "%27", "'", "%28", "(", "%29", ")", "%2A", "*")

// One immutable matcher per process. All streams, including the decoded report
// pass, share these bytes, never a global list or a persisted worker manifest.
type secretPattern struct {
	value, mask []byte
	single      bool
}
type Matcher struct {
	patterns map[[6]byte][]secretPattern
	longest  int
	prefix   int
}

func NewMatcher(items []protocol.Credential) *Matcher {
	return NewLoginMatcher(items, nil)
}

func (m *Matcher) key(b []byte) (key [6]byte) {
	copy(key[:], b[:m.prefix])
	return key
}

// NewLoginMatcher lowers the minimum only for separately echoed proxy passwords.
func NewLoginMatcher(items, passwords []protocol.Credential) *Matcher {
	m := &Matcher{patterns: make(map[[6]byte][]secretPattern), prefix: 6}
	if len(passwords) > 0 {
		m.prefix = 1
	}
	m.add(items, 6)
	m.add(passwords, 1)
	// Track authorization links across PTY chunks, with the same prefix
	// buffering and longest-match rule as a complete proxy URI.
	if m.prefix == 1 {
		for _, scheme := range []string{"https://", "http://"} {
			key := m.key([]byte(scheme))
			m.patterns[key] = append(m.patterns[key], secretPattern{value: []byte(scheme)})
			m.longest = max(m.longest, len(scheme))
		}
	}
	for _, group := range m.patterns {
		slices.SortStableFunc(group, func(a, b secretPattern) int { return len(b.value) - len(a.value) })
	}
	return m
}

func (m *Matcher) add(items []protocol.Credential, minimum int) {
	for _, c := range items {
		mask := []byte("[REDACTED_SECRET:" + c.Name + "]")
		add := func(v string) {
			if len(v) < minimum {
				return
			}
			key := m.key([]byte(v))
			for _, p := range m.patterns[key] {
				if string(p.value) == v {
					return
				}
			}
			m.patterns[key] = append(m.patterns[key], secretPattern{[]byte(v), mask, len(c.Value) == 1})
			m.longest = max(m.longest, len(v))
		}
		v := string(c.Value)
		lf := strings.ReplaceAll(v, "\r\n", "\n")
		seen := map[string]bool{}
		for _, form := range []string{v, lf, strings.TrimSpace(lf), strings.ReplaceAll(lf, "\n", "\r\n"), strings.ReplaceAll(lf, "\n", ""), strings.ReplaceAll(lf, "\n", "\\n")} {
			if len(form) < minimum || seen[form] {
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
}

func (m *Matcher) Clear() {
	for _, group := range m.patterns {
		for _, p := range group {
			clear(p.value)
		}
	}
	clear(m.patterns)
	m.patterns = nil
}
func (m *Matcher) Redact(s string) string {
	if m == nil {
		return s
	}
	var out bytes.Buffer
	b := []byte(s)
	defer clear(b)
	_, _ = m.Stream(&out).emit(b, len(b))
	return out.String()
}

// Emit matches whose start is before limit. A match may consume the overlap
// too. Never pass a prefix of a still-possible match to the next writer.
func (s *Stream) emit(b []byte, limit int) (int, error) {
	m, dst := s.matcher, s.dst
	start := 0
	// Index by the shortest legal prefix. Avoid a full rescan of a long
	// report for every variant and each line of a multiline key.
	for pos := 0; pos < limit && pos+m.prefix <= len(b); {
		if s.inLink && (b[pos] <= ' ' || bytes.IndexByte([]byte("<>\"'|"), b[pos]) >= 0) {
			s.inLink = false
		}
		group := m.patterns[m.key(b[pos:])]
		var hit *secretPattern
		for k := range group {
			if !(s.inLink && group[k].single) && bytes.HasPrefix(b[pos:], group[k].value) {
				hit = &group[k]
				break
			}
		}
		if hit == nil {
			pos++
			continue
		}
		if hit.mask == nil {
			s.inLink = true
			pos += len(hit.value)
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

func (m *Matcher) Stream(dst io.Writer) *Stream { return &Stream{matcher: m, dst: dst} }

type Stream struct {
	matcher *Matcher
	dst     io.Writer
	pending []byte
	inLink  bool
}

func (s *Stream) Write(p []byte) (int, error) {
	s.pending = append(s.pending, p...)
	if limit := len(s.pending) - s.matcher.longest + 1; limit > 0 {
		n, err := s.emit(s.pending, limit)
		if err != nil {
			return 0, err
		}
		left := copy(s.pending, s.pending[n:])
		clear(s.pending[left:])
		s.pending = s.pending[:left]
	}
	return len(p), nil
}

// Prompt flushes interactive output immediately except a possible split secret.
// The normal bulk writer retains a fixed overlap for throughput.
func (s *Stream) Prompt(p []byte) error {
	if _, err := s.Write(p); err != nil {
		return err
	}
	limit := len(s.pending)
	for _, group := range s.matcher.patterns {
		for _, pattern := range group {
			for n := min(len(pattern.value)-1, len(s.pending)); n > len(s.pending)-limit; n-- {
				if bytes.Equal(s.pending[len(s.pending)-n:], pattern.value[:n]) {
					limit = len(s.pending) - n
					break
				}
			}
		}
	}
	n, err := s.emit(s.pending, limit)
	clear(s.pending[:n])
	s.pending = s.pending[n:]
	return err
}

func (s *Stream) Finish() error {
	_, err := s.emit(s.pending, len(s.pending))
	clear(s.pending)
	s.pending = nil
	return err
}
