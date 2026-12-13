package gateway

import "context"

type contextKey uint8

const (
	contextRequestID contextKey = iota
	contextClientIP
	contextRequestScheme
	contextNotFoundRedirect
	contextUserInfo
)

func contextString(ctx context.Context, key contextKey) string {
	value, _ := ctx.Value(key).(string)
	return value
}
