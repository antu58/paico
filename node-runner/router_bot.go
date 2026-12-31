package main

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Only native assistant/final records are eligible for a summary or a
// decision. Never project raw lines, tool arguments or diagnostic payloads.
func (s *workerSummary) accountEvent(line []byte) {
	var e struct {
		Type, Role, SessionID string
		Model                 json.RawMessage
		Usage                 json.RawMessage
		Ref                   string `json:"session_id"`
		Result                string
		IsError               bool `json:"is_error"`
		ExitCode              int
		ExitStatus            int `json:"exit_code"`
		Data                  struct {
			SessionID, Content string
			ToolRequests       []json.RawMessage
		}
		Content   json.RawMessage
		ToolCalls []json.RawMessage `json:"tool_calls"`
		Message   struct{ Content json.RawMessage }
	}
	if json.Unmarshal(line, &e) != nil {
		s.parseFailed = true
		return
	}
	if e.Type == "result" || e.Type == "turn.ended" || e.Type == "session.error" {
		s.terminalSeen = true
	}
	if s.engine == "kimi" && e.Role != "tool" && (e.Type == "usage.record" || e.Type == "usage" || e.Type == "result" || e.Type == "turn.ended") {
		s.usageModel(e.Model)
		s.usage.read(s.engine, e.Usage)
	}
	if e.ExitStatus != 0 {
		e.ExitCode = e.ExitStatus
	}
	if e.IsError || e.ExitCode != 0 || e.Type == "session.error" || e.Type == "error" {
		s.failed = true
		s.exitCode = e.ExitCode
		if e.Type == "result" && e.Result != "" && protocol.WorkerSummaryFailure(e.Result) != "" {
			s.set(e.Result)
		}
		return
	}
	ref := progressFirst(e.Ref, e.SessionID, e.Data.SessionID)
	if e.Type == "assistant.message" || e.Type == "result" || e.Type == "assistant" || e.Role == "assistant" || ref != "" {
		s.refreshSecrets()
	}
	if s.engine == "kimi" && e.Type == "session.resume_hint" || s.engine != "kimi" && (e.Type == "session.start" || e.Type == "session.resume" || e.Type == "system" || e.Type == "result") {
		s.captureSession(ref)
	}
	var answer string
	switch {
	case e.Type == "result":
		answer = e.Result
	case s.engine == "copilot" && e.Type == "assistant.message" && len(e.Data.ToolRequests) == 0:
		answer = e.Data.Content
	case s.engine == "cursor" && e.Type == "assistant", s.engine == "kimi" && e.Role == "assistant" && len(e.ToolCalls) == 0:
		content := e.Content
		if s.engine == "cursor" {
			content = e.Message.Content
		}
		var parts []struct{ Type, Text string }
		if json.Unmarshal(content, &answer) != nil && json.Unmarshal(content, &parts) == nil {
			for _, part := range parts {
				if part.Type == "text" {
					answer += part.Text
				}
			}
		}
	case e.Type == "tool.execution_start" || e.Type == "tool_call" || len(e.ToolCalls) > 0 || len(e.Data.ToolRequests) > 0:
		s.summary = ""
		s.question = nil
		s.live.event("tool", "正在调用工具", "")
	}
	if answer != "" {
		s.set(answer)
		s.live.event("message", "", s.summary)
	}
}

func decisionContext(history []protocol.WorkerDecisionPayload) string {
	var replies []string
	for _, d := range history {
		if d.OptionID != chooseTaskDirectory {
			replies = append(replies, cmp.Or(d.Guidance, d.CustomInput, d.OptionLabel, d.OptionID))
		}
	}
	return strings.Join(replies, "\n")
}

const chooseTaskDirectory = "choose_task_directory"

func confirmedTaskDirectory(history []protocol.WorkerDecisionPayload) string {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].OptionID == chooseTaskDirectory && strings.TrimSpace(history[i].CustomInput) != "" {
			return strings.TrimSpace(history[i].CustomInput)
		}
	}
	return ""
}

func directoryDecision(hint string) *protocol.WorkerQuestionPayload {
	summary := "请为本次任务确认一个具体的工作目录。"
	if hint != "" {
		summary += " 建议目录：" + hint
	}
	return &protocol.WorkerQuestionPayload{
		Kind: "decision", Title: "确认本次工作目录", Summary: summary,
		Guide:            "请填写这台电脑上已有目录的绝对路径。",
		AllowCustomInput: true,
		Options:          []protocol.WorkerOption{{ID: chooseTaskDirectory, Label: "使用填写的目录", Style: "primary"}, {ID: "cancel", Label: "取消任务", Style: "danger"}},
	}
}

func questionFromText(text string) *protocol.WorkerQuestionPayload {
	return parseWorkerQuestion(text, nil)
}

func parseWorkerQuestion(text string, cleanText func(string) string) *protocol.WorkerQuestionPayload {
	var event struct {
		Type string `json:"type"`
		protocol.WorkerQuestionPayload
	}
	// Decode an object, not an entire prose line. Only an explicit type
	// discriminator and a schema-valid payload can suspend the worker.
	if !strings.Contains(text, protocol.WorkerQuestion) && !strings.Contains(text, "device_question") {
		return nil
	}
	for _, at := range questionMarker.FindAllStringIndex(text, 32) {
		start := strings.LastIndexByte(text[:at[0]], '{')
		if start < 0 {
			continue
		}
		for tries := 0; tries < 8 && start >= 0; tries++ {
			event.WorkerQuestionPayload = protocol.WorkerQuestionPayload{}
			event.Type = ""
			if json.NewDecoder(strings.NewReader(text[start:])).Decode(&event) == nil && (event.Type == protocol.WorkerQuestion || event.Type == "device_question") {
				if q := validatedWorkerQuestion(event.WorkerQuestionPayload, cleanText); q != nil {
					return q
				}
			}
			start = strings.LastIndexByte(text[:start], '{')
		}
	}
	return nil
}

var questionMarker = regexp.MustCompile(`"type"\s*:\s*"(?:device|worker)_question"`)

func validatedWorkerQuestion(q protocol.WorkerQuestionPayload, cleanText func(string) string) *protocol.WorkerQuestionPayload {
	q.LiveRequest = "" // Only the adapter may bind an in-flight native RPC.
	q.ExpiresAt = time.Time{}
	if cleanText != nil {
		q = cleanWorkerQuestionText(q, cleanText)
	}
	q, ok := protocol.CleanWorkerQuestion(q)
	if !ok {
		return nil
	}
	q.QuestionID, q.NodeID, q.NodeName, q.SessionRef = "", "", "", ""
	return &q
}

var blockedPathPattern = regexp.MustCompile(`~?/[\pL\pN._@+\-/ ]+`)

func extractBlockedPath(diagnostic, fallback string) string {
	for _, line := range permissionErrorLines(diagnostic) {
		if matches := blockedPathPattern.FindAllString(line, -1); len(matches) > 0 {
			for _, m := range matches {
				candidate := expandUserHome(strings.TrimRight(m, "., "))
				if len(candidate) > 1 && filepath.IsAbs(candidate) {
					return candidate
				}
			}
		}
	}
	return strings.TrimSpace(fallback)
}

func macPrivacyPath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil {
		for _, dir := range []string{"Desktop", "Documents", "Downloads"} {
			if inside(filepath.Join(home, dir), path) {
				return true
			}
		}
	}
	if rest, ok := strings.CutPrefix(path, "/Volumes/"); ok {
		name, _, _ := strings.Cut(rest, "/")
		root, err := os.Stat("/Volumes")
		volume, statErr := os.Lstat(filepath.Join("/Volumes", name))
		return err == nil && statErr == nil && volume.IsDir() && directoryIdentity(root)[0] != directoryIdentity(volume)[0]
	}
	return false
}

// Classify only a failed operation. Paths are used locally to distinguish
// a macOS privacy restriction and are never attached to a failure frame.
func accessFailure(diagnostic string) string {
	if !hasPermissionError(diagnostic) {
		return ""
	}
	if runtime.GOOS == "darwin" && macPrivacyPath(extractBlockedPath(diagnostic, "")) {
		return "workspace_permission_denied"
	}
	return "access_denied"
}
