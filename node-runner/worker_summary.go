package main

import (
	"bytes"
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"github.com/antu58/skiff/packages/protocol"
)

// Consume bounded JSONL locally. Unstructured stdout, stderr, tool payloads,
// reasoning and provider errors are not eligible for a result summary.
// Project location clues are part of the agent's final text, subject to the
// same credential redaction and size bound; never infer them from tool logs.
const maxAgentEventBytes = 2 << 20

type workerSummary struct {
	live               *progressObserver
	paths              *cloudPathBoundary
	agyStepIndex       int
	agyStepType        string
	firstOutput        func()
	engine             string
	task               string
	line               []byte
	dropping           bool
	summary            string
	blockedReason      string
	failed             bool
	question           *protocol.WorkerQuestionPayload
	secrets            []string
	sessionRef         string
	failureDiagnostic  string
	pendingTools       map[string]string
	permissionFailures map[string]string
}

var (
	credentialField = regexp.MustCompile(`(?i)(?:authorization\s*[:=]\s*(?:bearer|basic)\s+|bearer\s+|(?:api[ _-]?key|access[_-]?token|refresh[_-]?token|token|password|passwd|secret|密码|密钥|令牌)["']?\s*[:=：]\s*)(?:"[^"\r\n]*"|'[^'\r\n]*'|[^\s"',;，；。]+)`)
	credentialShape = regexp.MustCompile(`(?:eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+|(?:sk-|github_pat_|ghp_|gho_|AIza)[A-Za-z0-9_-]{12,})`)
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
	return s.redactCredentials(s.paths.clean(text))
}

func (s *workerSummary) redactCredentials(text string) string {
	for _, secret := range s.secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "[redacted]")
		}
	}
	text = privateKey.ReplaceAllString(text, "[redacted]")
	text = credentialField.ReplaceAllString(text, "[redacted]")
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
	s.question = s.readQuestion(text)
	s.summary, s.blockedReason = "", ""
	switch {
	case s.commandBlocked(text):
		s.blockedReason = commandCapabilityBlocked
		s.question = nil
	case s.question != nil:
		// Never include the raw protocol in a result, even on an error exit.
	case questionMarker.MatchString(text):
		s.blockedReason = "执行器需要确认，但未返回有效选项。"
	case s.paths != nil && (incompleteWork.MatchString(text) || missingReport.MatchString(text)):
		s.blockedReason = "执行受阻，未完成交付：" + s.redact(text)
	default:
		s.summary = s.paths.repairSummaryPaths(protocol.BoundWorkerSummary(s.redact(text)))
	}
}

const commandCapabilityBlocked = "云电脑内置引擎仅支持工作目录内文件读写和检索，无法执行命令或脚本。请改用支持命令的设备或引擎。"
const commandObject = `(?:(?:shell|bash)(?:\s*(?:脚本|命令))?|脚本(?:\s*[/／]\s*命令(?:行)?)?|命令(?:行)?(?:\s*[/／]\s*脚本)?)`
const commandAction = `(?:执行|运行|调用)`

// "没有执行命令" describes an action; "没有命令执行权限" describes
// a capability. Match bare absence only with a capability noun.
var commandGap = regexp.MustCompile(`(?i)(?:不具备|缺少|不支持|无法|不能|未开放|无权|未能|没有可用的?)\s*(?:` + commandAction + `)?\s*` + commandObject +
	`|(?:没有|无|未提供)\s*(?:任何|可用的?)?\s*(?:` + commandAction + `)?\s*` + commandObject + `\s*(?:执行|运行)?的?(?:工具|权限|能力|通道|环境)` +
	`|(?:no|without) (?:a )?(?:shell|command execution) (?:access|tool|capability)|cannot (?:run|execute) (?:shell|commands|scripts)`)

const scriptOrCommand = `(?:` + commandObject + `|[./\w-]+\.(?:sh|py|ps1|bat|js)\b)`

var commandNotRun = regexp.MustCompile(`(?i)(?:没有|尚未|未能|未|没)(?:实际)?` + commandAction + `\s*(?:任何)?` + scriptOrCommand +
	`|` + scriptOrCommand + `\s*(?:尚未|未能|未|没有)(?:实际)?` + commandAction + `|did(?: not|n't) (?:execute|run) (?:commands?|scripts?|shell)`)
var negativeAction = regexp.MustCompile(`(?i)(?:不(?:需要|要再?|允许|用|必|得|能|可|支持|需)?|禁止|严禁|切勿|无(?:需|须|法)|勿|别|没有|未)\s*(?:实际|尝试)?` + commandAction + `|(?:do not|don't|never|without) (?:run|execute)`)
var commandRequest = regexp.MustCompile(`(?i)(?:` + commandAction + `|\b(?:run|execute)\s+)\s*(?:以下|这个|测试|指定的?)?\s*[\x60"']?(?:` + scriptOrCommand + `|commands?|scripts?)`)
var commandObstacle = regexp.MustCompile(`权限不足|权限受限|能力受限|缺少工具|执行受阻`)
var missingReport = regexp.MustCompile(`(?i)(?:报告|report\.txt)\s*(?:尚未|未能|未|没有)生成|(?:尚未|未能|未|没有)生成\s*(?:报告|report\.txt)`)
var incompleteWork = regexp.MustCompile(`(?:因权限|权限不足|权限受限|被拒绝访问|无法访问).{0,48}(?:未能|无法|失败|受阻)|(?:尚未|未能|无法)(?:实际)?(?:执行脚本|运行脚本|生成报告)|(?:尚未|未能|无法|没有)完成任务`)

func (s *workerSummary) commandBlocked(text string) bool {
	if s.paths == nil || (s.engine != "pi" && s.engine != "builtin_pi") {
		return false
	}
	// Check only the job, never our own appended instructions about shell.
	taskWantsCommand := commandRequest.MatchString(negativeAction.ReplaceAllString(s.task, ""))
	missing := missingReport.MatchString(text)
	// A capability disclaimer alone does not invalidate a completed file task.
	if commandGap.MatchString(text) && (taskWantsCommand || missing || incompleteWork.MatchString(text) || commandObstacle.MatchString(text) || s.question != nil) {
		return true
	}
	skipped := commandNotRun.MatchString(text)
	if skipped && (missing || commandObstacle.MatchString(text) || s.question != nil && s.question.Kind == "permission") {
		return true
	}
	return (skipped || missing) && taskWantsCommand
}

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
			if len(s.line)+len(chunk) <= maxAgentEventBytes {
				s.line = append(s.line, chunk...)
			} else {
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
	if !s.dropping && len(s.line) != 0 {
		s.event(s.line)
	}
	if s.dropping {
		s.live.event("status", "执行器产生较长输出（已省略）", "")
		s.summary = ""
		s.question = nil
	} // never reuse an earlier answer after an unreadable event
	s.line = s.line[:0]
	s.dropping = false
}

func (s *workerSummary) event(line []byte) {
	if s.engine == "gemini" {
		var e struct {
			Type, Role, Content, Status string
			SessionID                   string `json:"session_id"`
			Delta                       bool
		}
		if json.Unmarshal(line, &e) != nil {
			return
		}
		switch e.Type {
		case "init":
			if sessionIDPattern.MatchString(e.SessionID) {
				s.sessionRef = e.SessionID
			}
		case "message":
			if e.Role == "assistant" {
				if !e.Delta {
					s.summary = ""
				}
				s.set(s.summary + e.Content)
				s.live.delta(e.Content)
			}
		case "result":
			s.failed = e.Status != "success"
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
		}
	}
	// Pi's tool result is an object while Claude's terminal result is text.
	if json.Unmarshal(line, &event) != nil {
		s.observeText(line)
		return
	}
	var finalText string
	_ = json.Unmarshal(event.Result, &finalText)
	ref := event.SessionID
	if s.engine == "codex" && event.Type == "thread.started" {
		ref = event.ThreadID
	}
	if (s.engine == "codex" || s.engine == "claude") && sessionIDPattern.MatchString(ref) {
		s.sessionRef = ref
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
	case "pi", "builtin_pi":
		switch event.Type {
		case "message_update":
			switch event.AssistantMessageEvent.Type {
			case "text_delta":
				s.live.delta(event.AssistantMessageEvent.Delta)
			case "thinking_start":
				s.live.event("status", "正在分析任务", "")
			}
		case "message_start":
			if event.Message.Role == "assistant" {
				s.live.resetDelta()
				s.live.event("status", "正在生成回复", "")
				s.summary = ""
				s.question = nil
			}
		case "tool_execution_start":
			s.live.event("tool", progressToolActivity(event.ToolName, event.Args), "")
			s.summary = ""
			s.question = nil
			if s.pendingTools == nil {
				s.pendingTools = map[string]string{}
			}
			s.pendingTools[event.ToolCallID] = permissionToolKey(event.ToolName, event.Args)
		case "tool_execution_end":
			activity := "工具结束: " + event.ToolName
			if event.ToolError {
				activity = "工具报告异常: " + event.ToolName
			}
			s.live.event("tool", activity, "")
			key := s.pendingTools[event.ToolCallID]
			if key == "" {
				key = event.ToolCallID
			}
			s.toolOutcome(key, string(event.Result), event.ToolError)
		case "message_end":
			if event.Message.Role == "toolResult" && event.Message.ToolCallID != "" && event.Message.IsError {
				// Versions reporting the error only in message_end still
				// cannot manufacture a successful terminal result.
				key := s.pendingTools[event.Message.ToolCallID]
				if key == "" {
					key = event.Message.ToolCallID
				}
				s.toolOutcome(key, string(line), true)
			}
			if event.Message.Role != "assistant" {
				return
			}
			// The complete message below supersedes partial text.
			s.live.resetDelta()
			s.summary = ""
			s.question = nil
			var content []struct{ Type, Text, Name string }
			contentErr := json.Unmarshal(event.Message.Content, &content)
			if contentErr == nil {
				for _, part := range content {
					switch part.Type {
					case "text":
						s.live.event("message", "", part.Text)
					case "toolCall":
						s.live.event("tool", "准备调用工具: "+part.Name, "")
					}
				}
			}
			switch event.Message.StopReason {
			case "error", "aborted":
				s.failed = true
			case "stop", "length":
				var parts []string
				if contentErr != nil {
					return
				}
				for _, part := range content {
					if part.Type == "toolCall" {
						return
					}
					if part.Type == "text" {
						parts = append(parts, part.Text)
					}
				}
				s.set(strings.Join(parts, "\n"))
				s.failed = false
			}
		}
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
		case "item.completed":
			if event.Item.Type == "command_execution" {
				s.toolOutcome(event.Item.Command, event.Item.AggregatedOutput, event.Item.ExitCode != 0 || event.Item.Status == "failed")
			}
			if event.Item.Type == "agent_message" {
				s.set(event.Item.Text)
			} else {
				s.summary = ""
				s.question = nil
			}
		case "turn.failed":
			s.failed = true
			s.failureDiagnostic = string(line)
			// Preserve an explicitly requested suspension from the final answer.
			if s.question == nil {
				s.summary = ""
			}
		}
	case "claude":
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
			s.failed = event.IsError
			if s.failed {
				s.failureDiagnostic = finalText
			}
			if !s.failed {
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
			var terminal struct {
				Failed bool `json:"failed"`
			}
			_ = json.Unmarshal(line, &terminal)
			s.failed = terminal.Failed
			if s.failed {
				s.failureDiagnostic = event.Summary
			}
			s.set(event.Summary)
		}
	}
}

type agyProgressStep struct {
	Index                             int    `json:"step_index"`
	StepType                          string `json:"step_type"`
	TextDelta                         string `json:"text_delta"`
	Status, Command, Tool, Name, Text string
	ToolName                          string `json:"tool_name"`
}

// Agy 1.5.25 stream-json emits an init envelope with conversation_id and
// a terminal result envelope with status/response. Step updates may include
// tool output or partial text; they must never become the final answer.
func (s *workerSummary) agyEvent(line []byte) {
	var event struct {
		Event                                   string
		ConversationID                          string           `json:"conversation_id"`
		StepUpdate                              *agyProgressStep `json:"step_update"`
		Step                                    *agyProgressStep `json:"step"`
		Type, Status, Text, Command, Tool, Name string
		Result                                  struct {
			ConversationID string `json:"conversation_id"`
			Status         string
			Response       string
			Error          string
		}
	}
	if json.Unmarshal(line, &event) != nil {
		s.observeText(line)
		return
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
		if step.Index != s.agyStepIndex {
			s.live.finishDelta()
			s.agyStepIndex = step.Index
			s.agyStepType = ""
		}
		if step.StepType != "" {
			s.agyStepType = strings.ToLower(strings.TrimPrefix(strings.ToUpper(step.StepType), "CORTEX_STEP_TYPE_"))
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
		case s.agyStepType == "notify_user" || s.agyStepType == "assistant" || s.agyStepType == "assistant_message" || s.agyStepType == "planner_response" || s.agyStepType == "response" || s.agyStepType == "text" || s.agyStepType == "answer":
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
			s.sessionRef = event.ConversationID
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
		s.failed = event.Result.Status != "SUCCESS"
		if sessionIDPattern.MatchString(ref) {
			if s.sessionRef != "" && s.sessionRef != ref {
				s.failed = true
				s.failureDiagnostic = "Agy conversation ID changed"
				return
			}
			s.sessionRef = ref
		} else if !s.failed {
			s.failed = true
			return
		}
		if s.failed {
			s.failureDiagnostic = event.Result.Error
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
