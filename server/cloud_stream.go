package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// Keep the suffix of every channel Pi concatenates. Never flush a frame
// while its suffix could still be the start of the injected credential.
type modelStream struct {
	secret                  string
	tail                    map[string]string
	tools                   map[int]*strings.Builder
	block                   string
	next                    int
	ids                     map[string]int
	started, finished, done bool
}

func (s *modelStream) append(channel, part string) bool {
	v := s.tail[channel] + part
	if strings.Contains(v, s.secret) {
		return false
	}
	s.tail[channel] = strings.Clone(v[max(0, len(v)-len(s.secret)+1):])
	return true
}

func (s *modelStream) pending() bool {
	// Tool inputs are themselves incremental JSON. Hold until the second
	// decoding pass, even if the provider splits a Unicode escape.
	if s.finished || len(s.tools) > 0 {
		return true
	}
	for _, tail := range s.tail {
		for i := strings.IndexByte(tail, s.secret[0]); i >= 0; i = strings.IndexByte(tail, s.secret[0]) {
			if strings.HasPrefix(s.secret, tail[i:]) {
				return true
			}
			tail = tail[i+1:]
		}
	}
	return false
}

func (s *modelStream) clean(v any) bool {
	switch x := v.(type) {
	case string:
		return !strings.Contains(x, s.secret)
	case []any:
		for _, item := range x {
			if !s.clean(item) {
				return false
			}
		}
	case map[string]any:
		for k, item := range x {
			if strings.Contains(k, s.secret) || !s.clean(item) {
				return false
			}
		}
	}
	return true
}

func (s *modelStream) input(index int, v any) bool {
	part, ok := v.(string)
	if !ok {
		return false
	}
	b := s.tools[index]
	if b == nil {
		b = new(strings.Builder)
		s.tools[index] = b
	}
	b.WriteString(part)
	return s.append("arguments", part)
}

func (s *modelStream) complete() bool {
	if !s.finished || s.block != "" {
		return false
	}
	for _, b := range s.tools {
		raw := strings.TrimSpace(b.String())
		if raw == "" {
			continue
		}
		if raw[0] != '{' || !json.Valid([]byte(raw)) {
			return false
		}
		// Inspect every decoded token, including overwritten object members.
		dec := json.NewDecoder(strings.NewReader(raw))
		for {
			v, err := dec.Token()
			if err == io.EOF {
				break
			}
			if err != nil || !s.clean(v) {
				return false
			}
		}
	}
	s.done = true
	return true
}

func streamIndex(v any) (int, bool) {
	n, ok := v.(float64)
	return int(n), ok && n >= 0 && n < 1024 && float64(int(n)) == n
}

func (s *modelStream) openAI(event map[string]any) bool {
	choices, ok := event["choices"].([]any)
	if !ok || len(choices) > 1 {
		return false
	}
	if len(choices) == 0 {
		return event["usage"] != nil
	}
	choice, ok := choices[0].(map[string]any)
	if !ok || s.finished {
		return false
	}
	d, ok := choice["delta"].(map[string]any)
	if !ok || d["function_call"] != nil || d["reasoning_details"] != nil {
		return false
	}
	for _, field := range []string{"content", "reasoning_content", "reasoning", "reasoning_text"} {
		if d[field] == nil {
			continue
		}
		v, ok := d[field].(string)
		if !ok {
			return false
		}
		if field == "content" {
			if !s.append("text", v) {
				return false
			}
		} else if v != "" {
			// The pinned adapter consumes the first nonempty reasoning alias.
			if !s.append("thought", v) {
				return false
			}
			break
		}
	}
	if d["tool_calls"] != nil {
		tools, ok := d["tool_calls"].([]any)
		if !ok {
			return false
		}
		for _, raw := range tools {
			call, _ := raw.(map[string]any)
			i, ok := streamIndex(call["index"])
			if !ok || call["custom"] != nil {
				return false
			}
			if id, ok := call["id"].(string); ok && id != "" {
				if prev, found := s.ids[id]; found && prev != i {
					return false
				}
				s.ids[id] = i
			}
			fn, ok := call["function"].(map[string]any)
			if !ok {
				return false
			}
			if arg := fn["arguments"]; arg != nil && !s.input(i, arg) {
				return false
			}
		}
	}
	if reason := choice["finish_reason"]; reason != nil {
		if reason != "stop" && reason != "tool_calls" && reason != "length" {
			return false
		}
		s.finished = true
	}
	return true
}

func (s *modelStream) anthropic(event map[string]any, name string) bool {
	kind, _ := event["type"].(string)
	if name != "" && name != kind {
		return false
	}
	if kind == "ping" {
		return true
	}
	if !s.started {
		s.started = kind == "message_start" && event["message"] != nil
		return s.started
	}
	if kind == "message_stop" {
		return s.complete()
	}
	if s.finished {
		return false
	}
	d, _ := event["delta"].(map[string]any)
	if kind == "message_delta" {
		reason, _ := d["stop_reason"].(string)
		s.finished = reason != "" && s.block == ""
		return s.finished
	}
	i, ok := streamIndex(event["index"])
	// Pi assembles deltas by index. Only contiguous, non-overlapping
	// blocks can safely share the per-field suffix windows.
	if !ok || i != s.next {
		return false
	}
	block := s.block
	if kind == "content_block_start" {
		if block != "" {
			return false
		}
		b, _ := event["content_block"].(map[string]any)
		block, _ = b["type"].(string)
		s.block = block
		switch block {
		case "thinking":
			if b["signature"] != nil {
				sig, ok := b["signature"].(string)
				if !ok || !s.append("signature", sig) {
					return false
				}
			}
			fallthrough
		case "text":
			v, ok := b[block].(string)
			return (ok || b[block] == nil) && s.append(block, v)
		case "tool_use", "redacted_thinking":
			return true
		}
	}
	if block == "" {
		return false
	}
	if kind == "content_block_stop" {
		s.block = ""
		s.next++
		return true
	}
	if kind != "content_block_delta" {
		return false
	}
	switch d["type"] {
	case "input_json_delta":
		return block == "tool_use" && s.input(i, d["partial_json"])
	case "signature_delta":
		v, ok := d["signature"].(string)
		return block == "thinking" && ok && s.append("signature", v)
	case "text_delta", "thinking_delta":
		v, ok := d[block].(string)
		return ok && d["type"] == block+"_delta" && s.append(block, v)
	}
	return false
}

func forwardStream(w http.ResponseWriter, body io.Reader, key []byte, anthropic bool, limit int64) bool {
	s := modelStream{secret: string(key), tail: make(map[string]string), tools: make(map[int]*strings.Builder), ids: make(map[string]int)}
	reader := &io.LimitedReader{R: body, N: limit + 1}
	scan := bufio.NewScanner(reader)
	scan.Buffer(nil, 2<<20)
	var pending, data bytes.Buffer
	var name string
	sent := false
	flush := func() bool {
		w.Header().Set("Content-Type", "text/event-stream")
		sent = true
		_, err := pending.WriteTo(w)
		_ = http.NewResponseController(w).Flush()
		return err == nil
	}
	for {
		if !scan.Scan() {
			if s.done && reader.N > 0 && scan.Err() == nil && data.Len() == 0 && name == "" {
				return flush()
			}
			break
		}
		line := scan.Text()
		if reader.N == 0 || !utf8.ValidString(line) || strings.ContainsRune(line, '\r') || !s.append("raw", line+"\n") {
			break
		}
		if strings.HasPrefix(line, ":") {
			continue
		}
		if line != "" {
			field, value, ok := strings.Cut(line, ":")
			if !ok || s.done {
				break
			}
			value = strings.TrimPrefix(value, " ")
			if field == "event" && name == "" && value != "error" {
				name = value
				continue
			}
			if field != "data" {
				break
			}
			data.WriteString(value)
			data.WriteByte('\n')
			if data.Len() > 2<<20 {
				break
			}
			continue
		}
		if data.Len() == 0 && name == "" {
			continue
		}
		if !anthropic && name != "" && name != "message" {
			break
		}
		if !anthropic && data.String() == "[DONE]\n" {
			if !s.complete() {
				break
			}
			pending.WriteString("data: [DONE]\n\n")
		} else {
			var event map[string]any
			if json.Unmarshal(data.Bytes(), &event) != nil || event == nil || event["error"] != nil || !s.clean(event) {
				break
			}
			if anthropic {
				if !s.anthropic(event, name) {
					break
				}
			} else if !s.openAI(event) {
				break
			}
			// Re-encode so duplicate keys or alternate SSE framing cannot
			// give the downstream parser a different event from the guard.
			if name != "" {
				pending.WriteString("event: " + name + "\n")
			}
			pending.WriteString("data: ")
			pending.Write(mustJSON(event))
			pending.WriteString("\n\n")
		}
		name = ""
		data.Reset()
		if !s.pending() && !flush() {
			return false
		}
	}
	if !sent {
		jsonOut(w, 503, map[string]string{"error": "model stream unavailable"})
		return false
	}
	_, _ = io.WriteString(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"api_error\",\"message\":\"Invalid stream\"}}\n\n")
	return false
}
