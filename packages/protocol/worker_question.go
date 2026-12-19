package protocol

import (
	"regexp"
	"strings"
)

var workerOptionID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")
var workerSessionRef = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")

// CleanWorkerQuestion validates the typed payload before it becomes an actionable
// conversation card. The node identity and question ID are assigned by the server.
func CleanWorkerQuestion(q WorkerQuestionPayload) (WorkerQuestionPayload, bool) {
	q.Kind = strings.TrimSpace(q.Kind)
	if q.SessionRef != "" && !workerSessionRef.MatchString(q.SessionRef) {
		return q, false
	}
	if q.Kind != "permission" && q.Kind != "decision" {
		return q, false
	}
	clean := func(s string, max int) string {
		s = strings.TrimSpace(strings.ReplaceAll(strings.ToValidUTF8(s, "�"), "\x00", ""))
		if len(s) > max {
			s = strings.ToValidUTF8(s[:max], "")
		}
		return s
	}
	q.Title, q.Summary = clean(q.Title, 240), clean(q.Summary, 4096)
	q.Guide, q.BlockedPath = clean(q.Guide, 4096), clean(q.BlockedPath, 2048)
	if q.Title == "" || q.Summary == "" || len(q.Options) > 6 ||
		len(q.Options) == 0 && !(q.Kind == "decision" && q.AllowCustomInput) {
		return q, false
	}
	q.Options = append([]WorkerOption{}, q.Options...)
	seen := map[string]bool{}
	for i := range q.Options {
		o := &q.Options[i]
		o.ID, o.Label = strings.TrimSpace(o.ID), clean(o.Label, 2048)
		o.Description = clean(o.Description, 1024)
		if !workerOptionID.MatchString(o.ID) || seen[o.ID] || o.Label == "" {
			return q, false
		}
		seen[o.ID] = true
		switch o.Style {
		case "", "primary", "secondary", "danger":
		default:
			return q, false
		}
	}
	return q, true
}

// WorkerOptionAllowed checks a decision independently of the UI options.
// Cancel is always available, including when the original card omitted it.
func WorkerOptionAllowed(q WorkerQuestionPayload, id string) bool {
	q, ok := CleanWorkerQuestion(q)
	if !ok {
		return false
	}
	if id == "cancel" {
		return true
	}
	for _, option := range q.Options {
		if option.ID == id {
			return true
		}
	}
	return false
}
