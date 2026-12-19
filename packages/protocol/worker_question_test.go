package protocol

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestWorkerQuestionTransportAndValidation(t *testing.T) {
	q := WorkerQuestionPayload{Kind: "decision", Title: "选择", Summary: strings.Repeat("你", 1600), Options: []WorkerOption{{ID: "yes", Label: strings.Repeat("继续", 50), Style: "primary", Description: "  可保留原文  ", Recommended: true}}, AllowCustomInput: true}
	clean, ok := CleanWorkerQuestion(q)
	if !ok || len(clean.Summary) > 4096 || !utf8.ValidString(clean.Summary) {
		t.Fatal("invalid bounded question")
	}
	if !WorkerOptionAllowed(clean, "cancel") || !WorkerOptionAllowed(clean, "yes") || WorkerOptionAllowed(clean, "invalid") {
		t.Fatal("independent cancellation contract")
	}
	clean.SessionRef = "session"
	decision := WorkerDecisionPayload{QuestionID: "fixture", OptionID: "yes", OptionLabel: "继续", CustomInput: "备注", QuestionTitle: clean.Title, QuestionSummary: clean.Summary}
	wire := Message{Type: WorkerResume, SessionRef: "session", Job: &Job{ID: "fixture", SessionRef: "session", ResumeHistory: []WorkerDecisionPayload{decision}}, Decision: &decision, Question: &clean}
	b, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	var out Message
	if err = json.Unmarshal(b, &out); err != nil || out.Decision == nil || out.Job == nil || out.Job.ResumeHistory[0] != decision || out.Question == nil || out.Question.Kind != "decision" || out.SessionRef != "session" || out.Job.SessionRef != "session" || out.Question.SessionRef != "session" {
		t.Fatalf("transport: %+v %v", out, err)
	}
	if got := out.Question.Options[0]; got.Label != q.Options[0].Label || got.Description != "可保留原文" || !got.Recommended {
		t.Fatalf("option details lost: %+v", got)
	}
	free := WorkerQuestionPayload{Kind: "decision", Title: "Format", Summary: "Which format?", AllowCustomInput: true}
	if got, ok := CleanWorkerQuestion(free); !ok || got.Options == nil || WorkerOptionAllowed(got, "approve") {
		t.Fatal("free text must not imply any option")
	}
	for _, bad := range []WorkerQuestionPayload{
		{Kind: "permission", Title: "t", Summary: "s", AllowCustomInput: true},
		{Kind: "decision", Title: "t", Summary: "s"},
		{Kind: "unknown", Title: "t", Summary: "s", Options: q.Options},
		{Kind: "permission", Title: "", Summary: "s", Options: q.Options},
		{Kind: "permission", Title: "t", Summary: "s", Options: []WorkerOption{{ID: "yes", Label: "y"}, {ID: "yes", Label: "z"}}},
		{Kind: "decision", Title: "t", Summary: "s", Options: []WorkerOption{{ID: "yes", Label: "y", Style: "unknown"}}},
	} {
		if _, ok := CleanWorkerQuestion(bad); ok {
			t.Fatalf("accepted malformed question: %+v", bad)
		}
	}
}
