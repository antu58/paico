package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

// Small results stay in memory. Larger candidates spill to private files
// chosen by the runner, never to a model-supplied path or the work tree.
const reportBuffer = 64 << 10

type reportSpool struct {
	confidential bool
	scratch      *privateSpill
	buf          bytes.Buffer
	file         *os.File
	linked       bool
	size         int64
	err          error
}

func (b *reportSpool) Write(p []byte) (int, error) {
	if b.err != nil {
		return 0, b.err
	}
	if b.file == nil && len(p)+b.buf.Len() > reportBuffer {
		b.file, b.err = os.CreateTemp("", "paico-result-*")
		if b.err != nil {
			return 0, b.err
		}
		// On Unix the descriptor now owns the only reference, including on crash.
		if os.Remove(b.file.Name()) != nil {
			b.linked = true
		}
		var dst io.Writer = b.file
		if b.confidential {
			b.scratch = newPrivateSpill(b.file)
			dst = b.scratch
			defer clear(b.buf.Bytes())
		}
		if _, b.err = b.buf.WriteTo(dst); b.err != nil {
			return 0, b.err
		}
	}
	var n int
	if b.file == nil {
		n, b.err = b.buf.Write(p)
	} else if b.scratch != nil {
		n, b.err = b.scratch.Write(p)
	} else {
		n, b.err = b.file.Write(p)
	}
	b.size += int64(n)
	return n, b.err
}
func (b *reportSpool) reset() {
	if b == nil {
		return
	}
	if b.confidential {
		clear(b.buf.Bytes())
	}
	if b.file != nil {
		b.file.Close()
		if b.linked {
			_ = os.Remove(b.file.Name())
		}
	}
	*b = reportSpool{}
}
func (b *reportSpool) section(start, end int64) *io.SectionReader {
	var r io.ReaderAt = b.file
	if b.scratch != nil {
		r = b.scratch
	} else if b.file == nil {
		r = bytes.NewReader(b.buf.Bytes())
	}
	return io.NewSectionReader(r, start, end-start)
}
func (s *workerSummary) closeReports() {
	s.largeLine.reset()
	s.geminiText.reset()
	s.report.reset()
	for _, v := range s.parts {
		v.reset()
	}
}

// Decode a large JSON string incrementally. Escape sequences (including
// UTF-16 pairs) and UTF-8 codepoints always stay in one decoding window.
func decodeEventString(in *bufio.Reader, dst *reportSpool) error {
	var encoded []byte
	for {
		c, err := in.ReadByte()
		if err != nil {
			return err
		}
		if c != '"' {
			encoded = append(encoded, c)
		}
		if c == '\\' {
			escape, err := in.ReadByte()
			if err != nil {
				return err
			}
			encoded = append(encoded, escape)
			if escape == 'u' {
				var digits [4]byte
				if _, err = io.ReadFull(in, digits[:]); err != nil {
					return err
				}
				encoded = append(encoded, digits[:]...)
				if (digits[0] == 'D' || digits[0] == 'd') && strings.ContainsRune("89aAbB", rune(digits[1])) {
					if look, _ := in.Peek(6); len(look) == 6 && look[0] == '\\' && look[1] == 'u' {
						encoded = append(encoded, look...)
						in.Discard(6)
					}
				}
			}
		}
		if c != '"' {
			if len(encoded) < reportBuffer {
				continue
			}
			if next, _ := in.Peek(1); len(next) > 0 && !utf8.RuneStart(next[0]) {
				continue
			}
		}
		var value string
		if err := json.Unmarshal(append(append([]byte{'"'}, encoded...), '"'), &value); err != nil {
			return err
		}
		if _, err := io.WriteString(dst, strings.ReplaceAll(value, "\x00", "")); err != nil {
			return err
		}
		encoded = encoded[:0]
		if c == '"' {
			return nil
		}
	}
}

// Preserve the existing per-engine event validation, including late type,
// role, error and tool fields. Only final answer fields selected by those
// adapters may dereference a candidate. Unselected strings are discarded.
func (s *workerSummary) largeEvent() error {
	line := s.largeLine
	defer func() {
		line.reset()
		s.largeLine = nil
		for _, v := range s.parts {
			v.reset()
		}
		s.parts = nil
	}()
	if line.err != nil {
		return line.err
	}
	in := bufio.NewReader(line.section(0, line.size))
	var envelope bytes.Buffer
	s.parts = make(map[string]*reportSpool)
	for {
		c, err := in.ReadByte()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if c != '"' {
			envelope.WriteByte(c)
		} else {
			part := &reportSpool{confidential: s.injected != nil}
			if err := decodeEventString(in, part); err != nil {
				part.reset()
				return err
			}
			if part.file == nil {
				encoded, _ := json.Marshal(part.buf.String())
				envelope.Write(encoded)
			} else {
				var random [24]byte
				rand.Read(random[:])
				key := "report-" + hex.EncodeToString(random[:])
				s.parts[key] = part
				envelope.WriteString(`"` + key + `"`)
			}
		}
		if envelope.Len() > maxAgentEventBytes {
			return errors.New("invalid control envelope")
		}
	}
	if !json.Valid(envelope.Bytes()) {
		return errors.New("invalid result")
	}
	s.event(envelope.Bytes())
	return nil
}

func (s *workerSummary) appendCandidate(dst *reportSpool, text string) {
	dst.confidential = s.injected != nil
	for len(text) > 0 {
		n := len(text)
		var matched string
		for key := range s.parts {
			if i := strings.Index(text, key); i >= 0 && i < n {
				n = i
				matched = key
			}
		}
		io.WriteString(dst, strings.ReplaceAll(strings.ToValidUTF8(text[:n], "�"), "\x00", ""))
		if matched == "" {
			return
		}
		part := s.parts[matched]
		if _, err := io.Copy(dst, part.section(0, part.size)); err != nil {
			dst.err = err
			return
		}
		text = text[n+len(matched):]
	}
}

// FindReaderIndex runs the regexp automaton over the complete stream,
// including unbounded fields, private-key blocks and credentials split
// across deltas. Copy only the intervening safe ranges. Never publish a
// truncated/partially cleaned candidate on a storage error.
func (s *workerSummary) cleanReport(src, dst *reportSpool) error {
	if src.err != nil {
		return src.err
	}
	// Independent JSON deltas may reassemble a value only after decoding.
	// A bounded overlap pass precedes generic regexes and transport chunking.
	if s.injected != nil {
		clean := &reportSpool{}
		defer clean.reset()
		filter := &secretStream{matcher: s.injected, dst: clean}
		if _, err := io.Copy(filter, src.section(0, src.size)); err != nil {
			return err
		}
		if err := filter.finish(); err != nil {
			return err
		}
		src = clean
	}
	patterns := []string{privateKey.String(), credentialField.String(), credentialShape.String(), progressURLCredential.String()}
	for _, secret := range s.secrets {
		if secret != "" {
			patterns = append(patterns, regexp.QuoteMeta(secret))
		}
	}
	if s.paths != nil {
		roots := []string{`/tmp/skiff-`, `/data/cloud-`, `/data/bot-workspaces`}
		for _, root := range s.paths.roots {
			roots = append(roots, regexp.QuoteMeta(root.path))
		}
		patterns = append(patterns, `(?:file://)?(?:`+strings.Join(roots, "|")+`)[^\s"'<>]*`)
	}
	for i, v := range patterns {
		patterns[i] = "(?:" + v + ")"
	}
	re, err := regexp.Compile(strings.Join(patterns, "|"))
	if err != nil {
		return err
	}
	reader := bufio.NewReader(nil)
	for pos := int64(0); pos < src.size; {
		reader.Reset(src.section(pos, src.size))
		match := re.FindReaderIndex(reader)
		end := src.size
		if match != nil {
			end = pos + int64(match[0])
		}
		if _, err = io.CopyN(dst, src.section(pos, end), end-pos); err != nil {
			return err
		}
		if match == nil {
			break
		}
		next := pos + int64(match[1])
		replacement := "[redacted]"
		if next-end <= reportBuffer {
			raw := make([]byte, next-end)
			if _, err = io.ReadFull(src.section(end, next), raw); err != nil {
				return err
			}
			if clean := s.paths.repairSummaryPaths(s.redact(string(raw))); clean != string(raw) || secretMask.Match(raw) {
				replacement = clean
			}
		}
		if _, err = io.WriteString(dst, replacement); err != nil {
			return err
		}
		pos = next
	}
	return dst.err
}

// Keep the opening findings and final conclusion, not just the first
// screen of a multi-section document. Offsets in the attachment are unchanged.
func reportAbstract(head, tail string) string {
	const opening = 1100
	const closing = protocol.MaxWorkerSummaryChars - opening - 3
	start, end := []rune(head), []rune(tail)
	return string(start[:min(opening, len(start))]) + "\n…\n" + string(end[max(0, len(end)-closing):])
}

func (s *workerSummary) setSpool(src *reportSpool) {
	defer src.reset()
	s.report.reset()
	s.summary, s.report, s.question, s.blockedReason = "", &reportSpool{}, nil, ""
	// Apply the same fail-closed decision boundary as a small final
	// response. Oversized control envelopes are not device reports.
	if src.err == nil && questionMarker.MatchReader(bufio.NewReader(src.section(0, src.size))) {
		s.blockedReason = "执行器需要确认，但未返回有效选项。"
		return
	}
	if src.err == nil && s.paths != nil && (incompleteWork.MatchReader(bufio.NewReader(src.section(0, src.size))) || missingReport.MatchReader(bufio.NewReader(src.section(0, src.size)))) {
		s.blockedReason = "执行受阻，未完成交付"
		return
	}
	if err := s.cleanReport(src, s.report); err != nil {
		s.report.err = err
		s.summary = "…"
		return
	}
	head := make([]byte, min(s.report.size, int64(protocol.MaxWorkerSummaryBytes+utf8.UTFMax)))
	if _, err := io.ReadFull(s.report.section(0, int64(len(head))), head); err != nil {
		s.report.err = err
		s.summary = "…"
		return
	}
	s.summary = protocol.BoundWorkerSummary(string(head))
	if s.report.size == int64(len(head)) && s.summary == string(head) {
		s.report.reset()
		s.report = nil
		return
	}
	tail := make([]byte, len(head))
	if _, err := io.ReadFull(s.report.section(s.report.size-int64(len(tail)), s.report.size), tail); err != nil {
		s.report.err = err
		return
	}
	s.summary = reportAbstract(string(head), string(tail))
}
