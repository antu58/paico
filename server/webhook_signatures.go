package main

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

const webhookSampleBody = `{"event":"skiff.sample","message":"This is a sample webhook. Analyze the event only; do not execute any task."}`

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// A timestamped sample must be generated at execution time. All other
// signatures can be precomputed without introducing shell interpolation.
func webhookSampleCurl(adapter, secret, url string) string {
	base := "curl -X POST " + shellQuote(url) + " -H 'Content-Type: application/json' --data-binary " + shellQuote(webhookSampleBody)
	switch adapter {
	case "standard":
		return base + " -H " + shellQuote("X-Skiff-Signature-256: sha256="+webhookdriver.Hex(secret, []byte(webhookSampleBody)))
	case "stripe":
		return "ts=$(date +%s); sig=$(printf '%s.%s' \"$ts\" " + shellQuote(webhookSampleBody) + " | openssl dgst -sha256 -mac HMAC -macopt " + shellQuote("hexkey:"+hex.EncodeToString([]byte(secret))) + " -hex | awk '{print $NF}'); " + base + " -H \"Stripe-Signature: t=$ts,v1=$sig\""
	default:
		h := webhookdriver.SampleHeaders(adapter, secret, "", []byte(webhookSampleBody), time.Now())
		h.Del("X-Skiff-Delivery-Id")
		for k, v := range h {
			base += " -H " + shellQuote(k+": "+v[0])
		}
		return base
	}
}

func webhookSafeKey(s, secret string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if s != "" && (len(s) > 512 || redactWebhookText(s, secret) != s) {
		return "hash:" + digest(s)
	}
	return s
}

// Free-text error messages sometimes contain credentials outside structured
// fields. Scrub common forms as well as the exact entrance secret.
var webhookSensitiveText = regexp.MustCompile(`(?i)(\b(?:password|passwd|secret|token|api[-_ ]?key|authorization|cookie|private[-_ ]?key)\b\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;]+)`)
var webhookBearerText = regexp.MustCompile(`(?i)\bBearer[ \t]+[^\s"',;]+`)
var webhookPrivateKeyText = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)

func redactWebhookText(text, secret string) string {
	if secret != "" {
		text = strings.ReplaceAll(text, secret, "[redacted]")
	}
	text = webhookPrivateKeyText.ReplaceAllString(text, "[redacted]")
	text = webhookBearerText.ReplaceAllString(text, "Bearer [redacted]")
	text = webhookSensitiveText.ReplaceAllString(text, "${1}[redacted]")
	return text
}

// Store only bounded JSON with explicit credential fields removed. Non-JSON
// input may contain arbitrary binary/credentials, so record only its size.
func webhookPreview(obj map[string]any, body []byte, secret string) string {
	if obj == nil {
		return fmt.Sprintf("[非 JSON 载荷，%d 字节，未保存原文]", len(body))
	}
	goal, _ := webhookGoal(obj, body, secret)
	return textPreview(goal, 8000)
}

func webhookGoal(obj map[string]any, body []byte, secret string) (string, bool) {
	if len(obj) == 0 || len(body) > 128<<10 || !json.Valid(body) {
		return "", false
	}
	complete := true
	var clean func(any, int) any
	clean = func(v any, depth int) any {
		if depth > 12 {
			complete = false
			return "[已截断]"
		}
		switch x := v.(type) {
		case map[string]any:
			out := make(map[string]any, len(x))
			for k, item := range x {
				safeKey := redactWebhookText(k, secret)
				key := strings.ToLower(strings.NewReplacer("-", "", "_", "", " ", "").Replace(k))
				if strings.Contains(key, "secret") || strings.Contains(key, "password") || strings.Contains(key, "passwd") || strings.Contains(key, "token") || strings.Contains(key, "credential") || strings.Contains(key, "authorization") || strings.Contains(key, "cookie") || strings.Contains(key, "apikey") || strings.Contains(key, "privatekey") || strings.Contains(key, "signature") {
					out[safeKey] = "[redacted]"
				} else {
					out[safeKey] = clean(item, depth+1)
				}
			}
			return out
		case []any:
			if len(x) > 100 {
				complete = false
				x = x[:100]
			}
			for i, item := range x {
				x[i] = clean(item, depth+1)
			}
			return x
		case string:
			return redactWebhookText(x, secret)
		default:
			return x
		}
	}
	out := string(mustJSON(clean(obj, 0)))
	return out, complete && len(out) <= 32<<10
}
