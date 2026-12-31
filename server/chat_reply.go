package main

import (
	"strings"
	"unicode"
)

// Only fixed readiness errors are safe to surface verbatim in persisted
// queue failures. Never publish arbitrary runtime diagnostics.
func chatFailureReason(err error, fallback string) string {
	if failure, ok := err.(turnFailure); ok {
		return failure.reason()
	}
	if category := failureClass(err); category == hostInputTooLarge || category == hostContextCapacity || category.cliCode() != "" {
		return category.reason()
	}
	return fallback
}

type chatModelReply struct {
	original        *fullText
	normalBudget    int
	thinkingMS      *int64
	streamed        bool
	historyAudience string
	background      bool
	reported        []string
	resources       resultRefs
	beforeLinks     string
	Text            string `json:"text"`
	Thinking        string `json:"thinking"`
}

func (a *app) publicHandoffText(value string) bool {
	lower := strings.ToLower(value)
	if a.sourceSecret != "" && strings.Contains(value, a.sourceSecret) {
		return false
	}
	if strings.ContainsAny(value, "\\\x00\r\n\t") || strings.Contains(strings.ReplaceAll(value, " / ", " "), "/") ||
		strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	for _, marker := range []string{"bearer ", "api_key", "api-key", "apikey", "access_token", "refresh_token", "token=", "password", "secret="} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	for _, field := range strings.Fields(lower) {
		if strings.HasPrefix(field, "sk-") || strings.HasPrefix(field, "eyj") {
			return false
		}
	}
	return true
}
