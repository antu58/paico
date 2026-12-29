package main

import (
	"encoding/json"
	"io"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func reportText(t *testing.T, b *reportSpool) string {
	t.Helper()
	if b == nil || b.err != nil {
		t.Fatal("missing report")
	}
	var text strings.Builder
	if _, err := io.Copy(&text, b.section(0, b.size)); err != nil {
		t.Fatal(err)
	}
	return text.String()
}
func TestReportRejectsMalformedEnvelopeAndControlText(t *testing.T) {
	s := newWorkerSummary("claude", nil, "")
	defer s.closeReports()
	s.set("previous candidate")
	s.Write([]byte(`{"result":"` + strings.Repeat("x", maxAgentEventBytes)))
	s.flush()
	if s.summary != "" || s.report != nil {
		t.Fatal("invalid event announced a report")
	}
	s.set(strings.Repeat("x", 2*reportBuffer) + `{"type":"worker_question"}`)
	if s.summary != "" || s.blockedReason == "" {
		t.Fatal("decision control published as output")
	}
}

func TestLargeDeltaReportAndStreamingScrub(t *testing.T) {
	s := newWorkerSummary("gemini", nil, "")
	defer s.closeReports()
	s.event([]byte(`{"type":"message","role":"assistant","content":"Start\npass"}`))
	fragment := strings.Repeat("z", reportBuffer)
	for _, content := range []string{"word=\\\"" + fragment, fragment, fragment + "\\\"\\nConclusion ✓"} {
		s.event([]byte(`{"type":"message","role":"assistant","delta":true,"content":"` + content + `"}`))
	}
	if s.geminiText.file == nil {
		t.Fatal("delta stream stayed in RAM")
	}
	s.event([]byte(`{"type":"result","status":"success"}`))
	if s.summary != "Start\n[redacted]\nConclusion ✓" || s.report != nil {
		t.Fatal("unbounded field crossed redaction boundary")
	}
}

func TestFailedResultPreservesScrubbedReport(t *testing.T) {
	s := newWorkerSummary("claude", nil, "")
	defer s.closeReports()
	s.set("Execution failed\n" + strings.Repeat("details\n", 400) + "password=fixture-value")
	conn, frames := workerSocket(t)
	conn.finishWorkerReport(&protocol.Job{ID: "run", ResumeHistory: []protocol.WorkerDecisionPayload{{QuestionID: "current"}}}, "failed", s.summary, s.report, nil)
	chunk := requireFrame(t, frames, protocol.WorkerReportChunk, "run")
	last := requireFrame(t, frames, protocol.WorkerResult, "run")
	if last.DecisionID != "current" || chunk.DecisionID != "current" || last.Status != "failed" || last.ReportBytes != int64(len(chunk.ReportChunk)) ||
		!strings.Contains(chunk.ReportChunk, "[redacted]") || strings.Contains(chunk.ReportChunk, "fixture-value") {
		t.Fatal("failed result must preserve only the scrubbed report")
	}
}

func TestReportChunksAndSummary(t *testing.T) {
	s := newWorkerSummary("claude", nil, "")
	s.set(strings.Repeat("✓", protocol.MaxWorkerSummaryChars))
	if s.report != nil || utf8.RuneCountInString(s.summary) != protocol.MaxWorkerSummaryChars {
		t.Fatal("short result duplicated")
	}
	raw := strings.Repeat("Review ✓\n", 220000) + "end"
	event, err := json.Marshal(map[string]string{"type": "result", "result": raw})
	if err != nil {
		t.Fatal(err)
	}
	if len(event) <= maxAgentEventBytes {
		t.Fatal("test must exceed old JSONL ceiling")
	}
	_, _ = s.Write(event)
	s.flush()
	if s.report == nil || s.report.file == nil || !strings.HasSuffix(s.summary, "end") || reportText(t, s.report) != raw || utf8.RuneCountInString(s.summary) != protocol.MaxWorkerSummaryChars {
		t.Fatal("structured report clipped")
	}
	// A field crossing a chunk boundary is sanitized before either projection.
	marker := "personal fixture"
	s.set(strings.Repeat("x", protocol.MaxReportChunkBytes-3) + " password=\"" + marker + "\"\n" + strings.Repeat("✓", 70000))
	if !strings.Contains(reportText(t, s.report), "[redacted]") || strings.Contains(reportText(t, s.report), marker) {
		t.Fatal("report not scrubbed")
	}
	want := reportText(t, s.report)
	conn, frames := workerSocket(t)
	conn.finishWorkerReport(&protocol.Job{ID: "run", ResumeHistory: []protocol.WorkerDecisionPayload{{QuestionID: "current"}}}, "succeeded", s.summary, s.report, nil)
	var assembled strings.Builder
	for assembled.Len() < len(want) {
		m := requireFrame(t, frames, protocol.WorkerReportChunk, "run")
		if m.DecisionID != "current" || m.ReportOffset != int64(assembled.Len()) || !utf8.ValidString(m.ReportChunk) || len(m.ReportChunk) > protocol.MaxReportChunkBytes {
			t.Fatal("bad report chunk")
		}
		assembled.WriteString(m.ReportChunk)
	}
	last := requireFrame(t, frames, protocol.WorkerResult, "run")
	if last.DecisionID != "current" || last.ReportBytes != int64(assembled.Len()) || last.Log != s.summary || assembled.String() != want || last.ReportChunk != "" {
		t.Fatal("report transport mismatch")
	}
	s.closeReports()
	s = newWorkerSummary("gemini", nil, "")
	defer s.closeReports()
	for _, d := range []string{strings.Repeat("r", 2000) + " pass", "word=\"" + marker + "\"\nfinal"} {
		event, _ := json.Marshal(map[string]any{"type": "message", "role": "assistant", "delta": true, "content": d})
		s.event(event)
	}
	s.event([]byte(`{"type":"result","status":"success"}`))
	if !strings.HasSuffix(reportText(t, s.report), "[redacted]\nfinal") || strings.Contains(reportText(t, s.report), marker) {
		t.Fatal("split field or tail dropped")
	}
}
