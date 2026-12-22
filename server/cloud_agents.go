package main

import (
	"strings"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
)

var cloudExternalEngines = protocol.ExternalEngines()

// Only fixed readiness errors are safe to surface verbatim in persisted
// queue failures. Never publish arbitrary runtime diagnostics.
func chatFailureReason(err error, fallback string) string {
	if category := failureClass(err); category == hostInputTooLarge || category.cliCode() != "" {
		return category.reason()
	}
	return fallback
}

type chatModelReply struct {
	memoryDelivery    *memoryDelivery
	MemoryAck         string `json:"memory_ack,omitempty"`
	NeedFull          bool   `json:"memory_need_full,omitempty"`
	NeedHandoff       bool   `json:"history_need_handoff,omitempty"`
	historyAudience   string
	Text              string `json:"text"`
	Thinking          string `json:"thinking"`
	ExternalSessionID string `json:"external_session_id"`
}

func (a *app) cloudPublicText(value string, modelID bool) bool {
	lower := strings.ToLower(value)
	if a.runtimeSecret != "" && strings.Contains(value, a.runtimeSecret) {
		return false
	}
	if strings.ContainsAny(value, "\\\x00\r\n\t") || (!modelID && strings.Contains(strings.ReplaceAll(value, " / ", " "), "/")) ||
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
