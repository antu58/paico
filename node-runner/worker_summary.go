package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

// Consume JSONL locally. Unstructured stdout, stderr, tool payloads,
// reasoning and provider errors are not eligible for a result summary.
// Project location clues are part of the agent's final text, subject to the
// same credential redaction as reports; never infer them from tool logs.
const maxAgentEventBytes = 2 << 20

type workerSummary struct {
	injected           *devicesecrets.Matcher
	outcome            workerOutcome
	live               *progressObserver
	paths              *cloudPathBoundary
	agyStepIndex       int
	agyStepType        string
	firstOutput        func()
	milestone          func(protocol.WorkerMilestonePayload)
	engine             string
	usage              workerUsage
	line               []byte
	dropping           bool
	summary            string
	report             *reportSpool
	largeLine          *reportSpool
	parts              map[string]*reportSpool
	geminiText         reportSpool
	blockedReason      string
	failed             bool
	exitCode           int
	question           *protocol.WorkerQuestionPayload
	secrets            []string
	profileHome        string
	sessionRef         string
	persistSession     func(string) error
	sessionErr         error
	failureDiagnostic  string
	pendingTools       map[string]string
	permissionFailures map[string]string
}

var (
	credentialField = regexp.MustCompile(maskPattern + `|(?i)(?:authorization\s*[:=]\s*(?:bearer|basic|oauth)\s+|(?:bearer|oauth)\s+|(?:cookie|authorization|oauth[_-]?token|api[ _-]?key|access[_-]?token|refresh[_-]?token|token|password|passwd|secret|密码|密钥|令牌)["']?\s*[:=：]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s"',;，；。]+)`)
	credentialShape = regexp.MustCompile(`(?:eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[A-Za-z0-9_-]{12,})`)
	privateKey      = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?(?:-----END [^-]*PRIVATE KEY-----|$)`)
)

func newWorkerSummary(engine string, env []string, loginToken string) *workerSummary {
	s := &workerSummary{engine: engine, secrets: []string{loginToken}}
	for _, entry := range env {
		key, value, _ := strings.Cut(entry, "=")
		key = strings.ToUpper(key)
		if strings.HasSuffix(key, "_KEY") || strings.HasSuffix(key, "_TOKEN") || strings.HasSuffix(key, "_PASSWORD") || strings.HasSuffix(key, "_SECRET") {
			s.secrets = append(s.secrets, value)
		}
		if strings.HasSuffix(key, "_PROXY") {
			if u, err := url.Parse(value); err == nil && u.User != nil {
				s.secrets = append(s.secrets, u.User.String())
				if password, ok := u.User.Password(); ok {
					s.secrets = append(s.secrets, password)
				}
			}
		}
	}
	return s
}

func (s *workerSummary) redact(text string) string {
	return s.redactCredentials(s.paths.clean(s.injected.Redact(text)))
}

func (s *workerSummary) redactCredentials(text string) string {
	text = s.injected.Redact(text)
	for _, secret := range s.secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	text = privateKey.ReplaceAllString(text, "[redacted]")
	text = credentialField.ReplaceAllStringFunc(text, maskedField)
	text = credentialShape.ReplaceAllString(text, "[redacted]")
	text = progressURLCredential.ReplaceAllString(text, "${1}[redacted]@")
	return text
}

func cleanWorkerQuestionText(q protocol.WorkerQuestionPayload, clean func(string) string) protocol.WorkerQuestionPayload {
	q.Title = clean(q.Title)
	q.Summary = clean(q.Summary)
	q.Guide = clean(q.Guide)
	q.BlockedPath = clean(q.BlockedPath)
	for i := range q.Options {
		q.Options[i].Label = clean(q.Options[i].Label)
		q.Options[i].Description = clean(q.Options[i].Description)
	}
	return q
}

func (s *workerSummary) readQuestion(text string) *protocol.WorkerQuestionPayload {
	if s.paths != nil {
		// Clean decoded fields before protocol limits can cut a host path.
		return parseWorkerQuestion(text, s.redact)
	}
	if q := questionFromText(text); q != nil {
		if clean, ok := protocol.CleanWorkerQuestion(cleanWorkerQuestionText(*q, s.redact)); ok {
			return &clean
		}
	}
	return nil
}

func (s *workerSummary) set(text string) {
	// Only a complete assistant record qualifies, never a log or tool result.
	if len(text) <= 4096 && strings.Contains(text, protocol.WorkerMilestone) {
		var event struct {
			Type string `json:"type"`
			protocol.WorkerMilestonePayload
		}
		decoder := json.NewDecoder(strings.NewReader(text))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&event) == nil && strings.TrimSpace(text[decoder.InputOffset():]) == "" && event.Type == protocol.WorkerMilestone {
			p := event.WorkerMilestonePayload
			p.Summary = s.redact(p.Summary)
			if s.milestone != nil && p.Seq == 0 && p.Valid() && s.redact(p.Key) == p.Key && s.redact(p.Digest) == p.Digest {
				s.milestone(p)
			}
			return
		}
	}
	if len(s.parts) > 0 || len(text) > reportBuffer {
		src := &reportSpool{}
		s.appendCandidate(src, text)
		if src.file != nil || src.err != nil {
			s.setSpool(src)
			return
		}
		text = src.buf.String()
	}
	text = s.injected.Redact(text)
	s.report.reset()
	s.question = s.readQuestion(text)
	s.summary, s.report, s.blockedReason = "", nil, ""
	switch {
	case s.question != nil:
		// Never include the raw protocol in a result, even on an error exit.
	case questionMarker.MatchString(text):
		s.blockedReason = "执行器需要确认，但未返回有效选项。"
	case s.paths != nil && (incompleteWork.MatchString(text) || missingReport.MatchString(text)) && protocol.WorkerSummaryFailure(text) == "":
		s.blockedReason = "执行受阻，未完成交付"
	default:
		// Scrub once before splitting: neither credentials nor virtual paths
		// can straddle a transport boundary and escape redaction.
		text = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(text, "�"), "\x00", ""))
		clean := s.paths.repairSummaryPaths(s.redact(text))
		s.summary = protocol.BoundWorkerSummary(clean)
		if clean != s.summary {
			s.summary = reportAbstract(clean, clean)
			s.report = &reportSpool{}
			s.report.Write([]byte(clean))
		}
	}
}

var missingReport = regexp.MustCompile(`(?i)(?:报告|report\.txt)\s*(?:尚未|未能|未|没有)生成|(?:尚未|未能|未|没有)生成\s*(?:报告|report\.txt)`)
var incompleteWork = regexp.MustCompile(`(?:因权限|权限不足|权限受限|被拒绝访问|无法访问).{0,48}(?:未能|无法|失败|受阻)|(?:尚未|未能|无法)(?:实际)?(?:执行脚本|运行脚本|生成报告)|(?:尚未|未能|无法|没有)完成任务`)

func isGuardrailDenial(line string) bool {
	return strings.Contains(line, "protected node files or credentials") || strings.Contains(line, "file identity changed")
}

func isPermissionErrorLine(line string) bool {
	line = strings.ToLower(line)
	return !isGuardrailDenial(line) && (strings.Contains(line, "operation not permitted") || strings.Contains(line, "eacces") || strings.Contains(line, "permission denied") || strings.Contains(line, "read-only file system"))
}

func permissionErrorLines(text string) []string {
	var failures []string
	for _, line := range strings.Split(text, "\n") {
		if isPermissionErrorLine(line) {
			failures = append(failures, line)
			continue
		}
		// JSONL tool events can contain several diagnostic lines (or text
		// blocks) in a single serialized line. If a guardrail denial is
		// present, check the decoded lines separately so it cannot mask a
		// genuine OS permission error elsewhere in the same event.
		if !isGuardrailDenial(strings.ToLower(line)) || !json.Valid([]byte(line)) {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(line))
		for {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			if value, ok := token.(string); ok {
				for _, decoded := range strings.Split(value, "\n") {
					if isPermissionErrorLine(decoded) {
						failures = append(failures, decoded)
					}
				}
			}
		}
	}
	return failures
}

func hasPermissionError(text string) bool {
	return len(permissionErrorLines(text)) > 0
}

func (s *workerSummary) toolOutcome(key, diagnostic string, failed bool) {
	s.outcome.tool(key, diagnostic, failed)
	if !failed {
		delete(s.permissionFailures, key)
		return
	}
	if lines := permissionErrorLines(diagnostic); len(lines) > 0 {
		if s.permissionFailures == nil {
			s.permissionFailures = map[string]string{}
		}
		diagnostic = strings.Join(lines, "\n")
		if len(diagnostic) > 4096 {
			diagnostic = diagnostic[:4096]
		}
		// Keep path provenance until the permission card selects its location.
		s.permissionFailures[key] = s.redactCredentials(diagnostic)
	}
}

func permissionToolKey(name string, args json.RawMessage) string {
	var file struct {
		Path     string `json:"path"`
		FilePath string `json:"file_path"`
	}
	if json.Unmarshal(args, &file) == nil {
		if file.Path != "" {
			return hash([]byte(name + ":" + file.Path))
		}
		if file.FilePath != "" {
			return hash([]byte(name + ":" + file.FilePath))
		}
	}
	return hash([]byte(name + ":" + string(args)))
}

func (s *workerSummary) permissionDiagnostic() string {
	var parts []string
	for _, failure := range s.permissionFailures {
		parts = append(parts, failure)
	}
	return strings.Join(parts, "\n")
}

func (s *workerSummary) Write(p []byte) (int, error) {
	n := len(p)
	if len(bytes.TrimSpace(p)) > 0 {
		s.live.markActivity()
	}
	if n > 0 && s.firstOutput != nil {
		s.firstOutput()
		s.firstOutput = nil
	}
	for len(p) > 0 {
		i := bytes.IndexByte(p, 10)
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !s.dropping {
			switch {
			case s.largeLine != nil:
				s.largeLine.Write(chunk)
			case len(s.line)+len(chunk) <= maxAgentEventBytes:
				s.line = append(s.line, chunk...)
			case bytes.HasPrefix(bytes.TrimSpace(s.line), []byte("{")) || len(bytes.TrimSpace(s.line)) == 0 && bytes.HasPrefix(bytes.TrimSpace(chunk), []byte("{")):
				s.largeLine = &reportSpool{confidential: s.injected != nil}
				s.largeLine.Write(s.line)
				s.largeLine.Write(chunk)
				s.line = nil
			default:
				s.line = nil
				s.dropping = true
			}
		}
		if i < 0 {
			break
		}
		s.flush()
		p = p[i+1:]
	}
	return n, nil
}

func (s *workerSummary) flush() {
	if s.largeLine != nil {
		if err := s.largeEvent(); err != nil {
			s.report.reset()
			// An unreadable event is not proof of a final answer. Never
			// upgrade noise or a previous candidate into a successful result.
			s.report = nil
			s.summary = ""
			s.question = nil
		}
	} else if !s.dropping && len(s.line) != 0 {
		s.event(s.line)
	}
	if s.dropping {
		s.live.event("status", "执行器产生较长输出（已省略）", "")
		s.summary = ""
		s.question = nil
	} // never reuse an earlier answer after an unreadable event
	if cap(s.line) > maxAgentEventBytes {
		s.line = nil
	} else {
		s.line = s.line[:0]
	}
	s.dropping = false
}

// A login may rotate during execution. Scrub both old and new credentials.
func (s *workerSummary) refreshSecrets() {
	if s.profileHome == "" {
		return
	}
	for _, secret := range cliSecrets(s.profileHome, s.engine) {
		if !slices.Contains(s.secrets, secret) {
			s.secrets = append(s.secrets, secret)
		}
	}
}

func (s *workerSummary) captureSession(ref string) {
	if ref == "" {
		return
	}
	if !sessionIDPattern.MatchString(ref) || s.redactCredentials(ref) != ref || s.sessionRef != "" && ref != s.sessionRef {
		s.failed = true
		return
	}
	if s.sessionRef == "" && s.persistSession != nil {
		s.sessionErr = s.persistSession(ref)
	}
	s.sessionRef = ref
}

// Only terminal assistant content is a result. Never forward raw events,
// reasoning, tool output or a partial answer preceding a tool call.
func (s *workerSummary) managedEvent(line []byte) {
	var row struct {
		Type, ID, SessionID string
		Part                struct {
			Text, Reason string
			Tokens       json.RawMessage
		}
		Message struct {
			Role, StopReason string
			Model, Usage     json.RawMessage
			Content          []struct{ Type, Text string }
		}
	}
	if json.Unmarshal(line, &row) != nil {
		return
	}
	if s.engine == "pi-agent" {
		switch row.Type {
		case "session":
			s.captureSession(row.ID)
		case "message_end":
			if row.Message.Role != "assistant" {
				return
			}
			s.usageModel(row.Message.Model)
			s.usage.read(s.engine, row.Message.Usage)
			s.set("")
			switch row.Message.StopReason {
			case "error", "aborted":
				s.failed = true
			case "stop":
				s.refreshSecrets()
				var text strings.Builder
				for _, part := range row.Message.Content {
					if part.Type == "toolCall" {
						return
					}
					if part.Type == "text" {
						text.WriteString(part.Text)
					}
				}
				s.set(text.String())
			}
		}
		return
	}
	switch row.Type {
	case "step_start":
		s.geminiText.reset()
		s.set("")
		s.captureSession(row.SessionID)
	case "text":
		s.appendCandidate(&s.geminiText, row.Part.Text)
	case "step_finish":
		s.usage.read(s.engine, row.Part.Tokens)
		if row.Part.Reason == "stop" {
			s.refreshSecrets()
			s.finishCandidate()
		}
	case "error":
		s.failed = true
	}
}

func (s *workerSummary) finishCandidate() {
	if s.geminiText.file != nil || s.geminiText.err != nil {
		s.setSpool(&s.geminiText)
	} else {
		s.set(s.geminiText.buf.String())
	}
	s.geminiText.reset()
}

func (s *workerSummary) event(line []byte) {
	if isolatedCLI(s.engine) {
		s.accountEvent(line)
		return
	}
	if s.engine == "pi-agent" || s.engine == "opencode" {
		s.managedEvent(line)
		return
	}
	if s.engine == "gemini" {
		var e struct {
			Type, Role, Content, Status string
			Model                       json.RawMessage
			Stats                       json.RawMessage
			SessionID                   string `json:"session_id"`
			Delta                       bool
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		switch e.Type {
		case "init":
			s.usageModel(e.Model)
			if sessionIDPattern.MatchString(e.SessionID) {
				s.captureSession(e.SessionID)
			}
		case "message":
			if e.Role == "assistant" {
				if !e.Delta {
					s.geminiText.reset()
				}
				s.appendCandidate(&s.geminiText, e.Content)
				s.live.delta(e.Content)
			}
		case "error":
			s.failureDiagnostic = string(line)
		case "result":
			s.usage.read(s.engine, e.Stats)
			s.failed = e.Status != "success"
			if s.failed && s.failureDiagnostic == "" {
				s.failureDiagnostic = string(line)
			} else if !s.failed {
				s.finishCandidate()
				return
			}
			s.geminiText.reset()
		}
		return
	}
	if s.engine == "agy" {
		s.agyEvent(line)
		return
	}
	var event struct {
		Type                  string
		Summary, Response     string
		Model                 json.RawMessage
		Usage                 json.RawMessage
		Result                json.RawMessage
		IsError               bool   `json:"is_error"`
		ToolCallID            string `json:"toolCallId"`
		ToolName              string `json:"toolName"`
		ToolError             bool   `json:"isError"`
		Args                  json.RawMessage
		Text                  string
		Status                string
		Command               string
		Tool                  string
		AssistantMessageEvent struct {
			Type, Delta string
		} `json:"assistantMessageEvent"`
		ThreadID  string `json:"thread_id"`
		SessionID string `json:"session_id"`
		Message   struct {
			Model      json.RawMessage
			Role       string
			StopReason string
			ToolCallID string `json:"toolCallId"`
			IsError    bool   `json:"isError"`
			Content    json.RawMessage
		}
		Item struct {
			Type, Text, Command, Status, Tool, Server string
			Changes                                   []struct{ Path, Kind string }
			AggregatedOutput                          string `json:"aggregated_output"`
			ExitCode                                  int    `json:"exit_code"`
			Error                                     json.RawMessage
		}
	}
	// A tool result is an object while Claude's terminal result is text.
	if json.Unmarshal(line, &event) != nil {
		if s.engine == "qwen" {
			return
		}
		// Codex may use a string message rather than an assistant envelope.
		if event.Type == "error" {
			s.failureDiagnostic = string(line)
		}
		s.observeText(line)
		return
	}
	switch {
	case (s.engine == "claude" || s.engine == "qwen") && event.Type == "assistant":
		s.usageModel(event.Message.Model)
	case (s.engine == "claude" || s.engine == "qwen") && event.Type == "system":
		s.usageModel(event.Model)
	case s.engine == "codex" && event.Type == "turn.completed",
		(s.engine == "claude" || s.engine == "qwen") && event.Type == "result",
		s.engine == "pi" && event.Type == "worker_usage":
		s.usage.read(s.engine, event.Usage)
	}
	var finalText string
	_ = json.Unmarshal(event.Result, &finalText)
	ref := event.SessionID
	if s.engine == "codex" && event.Type == "thread.started" {
		ref = event.ThreadID
	}
	if s.engine == "qwen" {
		if event.Type == "result" || event.Type == "assistant" {
			s.refreshSecrets()
		}
		s.captureSession(ref)
	} else if (s.engine == "codex" || s.engine == "claude") && sessionIDPattern.MatchString(ref) {
		s.captureSession(ref)
	}
	if s.engine == "zcode" && event.Type == "result" && event.Response != "" {
		s.set(event.Response)
		return
	}
	if event.Type == protocol.WorkerQuestion && s.engine == "zcode" {
		s.set(string(line))
		return
	}
	switch s.engine {
	case "codex":
		switch event.Item.Type {
		case "command_execution":
			activity := "执行命令: " + event.Item.Command
			if event.Item.Status != "" {
				activity += " (" + event.Item.Status + ")"
			}
			s.live.event("command", activity, event.Item.AggregatedOutput)
		case "file_change":
			activity := "修改文件"
			if len(event.Item.Changes) > 0 {
				activity += ": " + event.Item.Changes[0].Path
			}
			s.live.event("file", activity, "")
		case "mcp_tool_call":
			s.live.event("tool", "调用工具: "+strings.Trim(event.Item.Server+"/"+event.Item.Tool, "/"), "")
		case "reasoning":
			s.live.event("status", "正在分析任务", "")
		case "agent_message":
			s.live.event("message", "", event.Item.Text)
		default:
			switch event.Type {
			case "thread.started", "turn.started":
				s.live.event("status", "执行器开始处理", "")
			case "turn.completed":
				s.live.event("status", "本轮执行结束", "")
			case "turn.failed", "error":
				s.live.event("status", "执行器报告异常", "")
			}
		}
		switch event.Type {
		case "item.started":
			s.summary = ""
			s.question = nil
		case "item.completed", "item.failed":
			item := event.Item
			if event.Type == "item.failed" {
				item.Status = "failed"
			}
			denied := item.Status == "denied" || item.Status == "declined" || item.Status == "rejected"
			diagnostic := item.AggregatedOutput + "\n" + string(item.Error)
			if denied {
				diagnostic += "\napproval denied"
			}
			switch item.Type {
			case "command_execution":
				s.toolOutcome(item.Command, diagnostic, item.ExitCode != 0 || item.Status == "failed" || denied)
			case "file_change":
				success := item.Status == "completed" || item.Status == "succeeded"
				if len(item.Changes) == 0 {
					s.outcome.file("", diagnostic, success)
				}
				for _, change := range item.Changes {
					s.outcome.file(change.Path, diagnostic, success)
				}
			case "mcp_tool_call":
				s.outcome.tool(item.Server+"/"+item.Tool, diagnostic, item.Status == "failed" || denied)
			}
			if event.Item.Type == "agent_message" {
				s.set(event.Item.Text)
			} else {
				s.summary = ""
				s.question = nil
			}
		case "error", "turn.failed":
			s.outcome.tool("codex", string(line), true)
			if s.failureDiagnostic == "" {
				s.failureDiagnostic = string(line)
			}
			if event.Type == "error" {
				break
			}
			s.failed = true
			// Preserve an explicitly requested suspension from the final answer.
			if s.question == nil {
				s.summary = ""
			}
		}
	case "claude", "qwen":
		if event.Type == "assistant" || event.Type == "user" {
			var parts []struct {
				Type, ID, Name, Text string
				Input, Content       json.RawMessage
				ToolUseID            string `json:"tool_use_id"`
				IsError              bool   `json:"is_error"`
			}
			if json.Unmarshal(event.Message.Content, &parts) == nil {
				if s.pendingTools == nil {
					s.pendingTools = map[string]string{}
				}
				for _, part := range parts {
					if part.Type == "text" && event.Type == "assistant" {
						s.live.event("message", "", part.Text)
					}
					if part.Type == "tool_use" {
						s.live.event("tool", progressToolActivity(part.Name, part.Input), "")
						s.pendingTools[part.ID] = permissionToolKey(part.Name, part.Input)
					}
					if part.Type == "tool_result" {
						activity := "工具返回结果"
						if part.IsError {
							activity = "工具报告异常"
						}
						s.live.event("tool", activity, "")
						key := s.pendingTools[part.ToolUseID]
						if key == "" {
							key = part.ToolUseID
						}
						s.toolOutcome(key, string(part.Content), part.IsError)
					}
				}
			}
		}
		if event.Type == "system" {
			s.live.event("status", "执行器状态更新", "")
		}
		if event.Type == "result" {
			s.live.event("message", "", finalText)
			s.failed = s.failed || event.IsError
			if s.failed {
				s.failureDiagnostic = finalText
			}
			if !s.failed || finalText != "" && protocol.WorkerSummaryFailure(finalText) != "" {
				s.set(finalText)
			} else if s.paths != nil {
				s.question = s.readQuestion(finalText)
			} else {
				s.question = questionFromText(s.redact(finalText))
			}
		}
	default:
		switch {
		case event.Command != "":
			s.live.event("command", "执行命令: "+event.Command, "")
		case event.Tool != "":
			s.live.event("tool", "调用工具: "+event.Tool, "")
		case event.Text != "" && s.engine == "pi":
			s.live.delta(event.Text)
		case event.Text != "":
			s.live.event("message", "", event.Text)
		case event.Summary != "":
			s.live.event("message", "", event.Summary)
		case event.Status != "":
			s.live.event("status", event.Status, "")
		}
		// Locally reviewed ZCode adapters must explicitly label their final
		// answer; a plain stdout tail cannot be distinguished from tool output.
		if event.Type == protocol.WorkerResult {
			s.live.resetDelta()
			var terminal struct {
				Failed   bool `json:"failed"`
				ExitCode int  `json:"exit_code"`
			}
			_ = json.Unmarshal(line, &terminal)
			s.exitCode = terminal.ExitCode
			s.failed = terminal.Failed || terminal.ExitCode != 0 || event.Status == "failed"
			if s.failed {
				s.failureDiagnostic = event.Summary
			}
			s.set(event.Summary)
		}
	}
}

type agyProgressStep struct {
	Index                             *int   `json:"step_index"`
	StepType                          string `json:"step_type"`
	TextDelta                         string `json:"text_delta"`
	Status, Command, Tool, Name, Text string
	ToolName                          string `json:"tool_name"`
}

// Agy 1.5.x stream-json emits an init envelope with conversation_id and
// a terminal result envelope with status/response. Step updates may include
// tool output or partial text; they must never become the final answer.
func (s *workerSummary) agyEvent(line []byte) {
	var event struct {
		Event                                   string
		Index                                   *int             `json:"step_index"`
		StepType                                string           `json:"step_type"`
		Denied                                  any              `json:"denied_actions"`
		ConversationID                          string           `json:"conversation_id"`
		StepUpdate                              *agyProgressStep `json:"step_update"`
		Step                                    *agyProgressStep `json:"step"`
		Type, Status, Text, Command, Tool, Name string
		Result                                  struct {
			ConversationID string `json:"conversation_id"`
			Usage          json.RawMessage
			Status         string
			ExitCode       int `json:"exit_code"`
			Response       string
			Error          string
			Denied         any `json:"denied_actions"`
		}
	}
	if json.Unmarshal(line, &event) != nil {
		s.observeText(line)
		return
	}
	if event.Event == "result" {
		s.usage.read(s.engine, event.Result.Usage)
	}
	if event.Event == "result" {
		s.refreshSecrets()
	}
	denied := event.Result.Denied
	if denied == nil {
		denied = event.Denied
	}
	switch v := denied.(type) {
	case []any:
		if len(v) > 0 {
			s.outcome.tool("agy", "approval denied", true)
		}
	case map[string]any:
		if len(v) > 0 {
			s.outcome.tool("agy", "approval denied", true)
		}
	}
	switch event.Event {
	case "step_update", "step":
		step := event.StepUpdate
		if step == nil {
			step = event.Step
		}
		if step == nil {
			break
		}
		if step.Index == nil {
			step.Index = event.Index
		}
		if step.StepType == "" {
			step.StepType = event.StepType
		}
		if step.Index != nil && *step.Index != s.agyStepIndex {
			s.live.finishDelta()
			s.agyStepIndex = *step.Index
			s.agyStepType = ""
		}
		if step.StepType != "" {
			s.agyStepType = strings.ToLower(strings.TrimPrefix(strings.ToUpper(strings.ReplaceAll(step.StepType, "-", "_")), "CORTEX_STEP_TYPE_"))
		}
		switch {
		case step.Command != "":
			s.live.event("command", "执行命令: "+step.Command, "")
		case step.ToolName != "" || step.Tool != "" || step.Name != "":
			s.live.event("tool", "调用工具: "+progressFirst(step.ToolName, step.Tool, step.Name), "")
		case strings.Contains(s.agyStepType, "command"):
			s.live.event("command", "正在执行命令", "")
		case strings.Contains(s.agyStepType, "tool"):
			s.live.event("tool", "正在调用工具", "")
		case strings.Contains(s.agyStepType, "file"):
			s.live.event("file", "正在处理文件", "")
		case s.agyStepType == "agent_response" || s.agyStepType == "notify_user" || s.agyStepType == "assistant" || s.agyStepType == "assistant_message" || s.agyStepType == "planner_response" || s.agyStepType == "response" || s.agyStepType == "text" || s.agyStepType == "answer":
			if step.Text != "" {
				s.live.event("message", "", step.Text)
			} else {
				s.live.delta(step.TextDelta)
			}
		default:
			s.live.event("status", "执行器正在处理任务", "")
		}
	case "init":
		s.live.event("status", "执行器开始处理", "")
		if sessionIDPattern.MatchString(event.ConversationID) {
			s.captureSession(event.ConversationID)
		}
	case "result":
		s.live.resetDelta()
		if event.Result.Status == "SUCCESS" {
			s.live.event("message", "", event.Result.Response)
		} else {
			s.live.event("status", "执行器报告异常", "")
		}
		ref := event.Result.ConversationID
		s.summary = ""
		s.question = nil
		s.exitCode = event.Result.ExitCode
		s.failed = event.Result.Status != "SUCCESS" || s.exitCode != 0

		if sessionIDPattern.MatchString(ref) {
			if s.sessionRef != "" && s.sessionRef != ref {
				s.failed = true
				s.failureDiagnostic = "Agy conversation ID changed"
				return
			}
			s.captureSession(ref)
		} else if !s.failed {
			s.failed = true
			return
		}
		if s.failed {
			s.failureDiagnostic = event.Result.Error
			if event.Result.Response != "" && (event.Result.Status == "SUCCESS" || protocol.WorkerSummaryFailure(event.Result.Response) != "") {
				s.set(event.Result.Response)
			}
			return
		}
		s.set(event.Result.Response)
	default:
		switch {
		case event.Command != "":
			s.live.event("command", "执行命令: "+event.Command, "")
		case event.Tool != "" || event.Name != "":
			s.live.event("tool", "调用工具: "+progressFirst(event.Tool, event.Name), "")
		case event.Text != "":
			s.live.event("message", "", event.Text)
		case event.Status != "":
			s.live.event("status", event.Status, "")
		}
	}
}

func (s *workerSummary) observeText(line []byte) {
	observeProgressText(s.live, line)
}

func observeProgressText(observer *progressObserver, line []byte) {
	// Never copy an unreadable JSON envelope into the snapshot.
	trimmed := bytes.TrimSpace(line)
	if !bytes.HasPrefix(trimmed, []byte("{")) && !bytes.HasPrefix(trimmed, []byte("[{")) {
		observer.event("output", "", string(line))
	}
}

func progressFirst(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// Only include recognized engineering arguments, not arbitrary tool payloads.
func progressToolActivity(name string, args json.RawMessage) string {
	if len(args) > 8<<10 {
		return "调用工具: " + name
	}
	var input struct {
		Command, Path string
		FilePath      string `json:"file_path"`
	}
	_ = json.Unmarshal(args, &input)
	if detail := progressFirst(input.Command, input.Path, input.FilePath); detail != "" {
		return "调用工具: " + name + " " + detail
	}
	return "调用工具: " + name
}
