package app

import (
	"strconv"
	"strings"
)

func stringClaim(claims map[string]any, key string) (string, bool) {
	value, ok := claims[key]
	if !ok {
		return "", false
	}
	switch typed := value.(type) {
	case string:
		typed = strings.TrimSpace(typed)
		return typed, typed != ""
	default:
		return "", false
	}
}

func boolClaim(claims map[string]any, key string) bool {
	value, ok := claims[key]
	if !ok {
		return false
	}
	switch typed := value.(type) {
	case bool:
		return typed
	case string:
		parsed, err := strconv.ParseBool(typed)
		return err == nil && parsed
	default:
		return false
	}
}

func verifiedStringClaim(claims map[string]any, valueKey, verifiedKey string) (string, bool) {
	value, ok := stringClaim(claims, valueKey)
	if !ok || !boolClaim(claims, verifiedKey) {
		return "", false
	}
	return value, true
}
