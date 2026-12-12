package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func webhookMAC(secret string, body []byte) []byte {
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(body)
	return h.Sum(nil)
}
func Hex(secret string, body []byte) string {
	return hex.EncodeToString(webhookMAC(secret, body))
}
func webhookHexEqual(encoded string, expected []byte) bool {
	decoded, err := hex.DecodeString(encoded)
	return err == nil && hmac.Equal(decoded, expected)
}
func webhookTimestamp(ts string, now time.Time) bool {
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	t := time.Unix(n, 0)
	return !t.Before(now.Add(-5*time.Minute)) && !t.After(now.Add(5*time.Minute))
}

// Standard Webhooks serializes the binary HMAC key as whsec_<base64>.
func standardKey(secret string) string {
	if encoded, ok := strings.CutPrefix(secret, "whsec_"); ok {
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(key) > 0 {
			return string(key)
		}
	}
	return secret
}

func verifyStandardHeaders(key string, headers http.Header, body []byte, now time.Time) bool {
	delivery, ts := headers.Get("webhook-id"), headers.Get("webhook-timestamp")
	if delivery == "" || !webhookTimestamp(ts, now) {
		return false
	}
	expected := webhookMAC(key, append([]byte(delivery+"."+ts+"."), body...))
	valid := false
	for _, line := range headers.Values("webhook-signature") {
		for _, part := range strings.Fields(line) {
			sig, ok := strings.CutPrefix(part, "v1,")
			got, err := base64.StdEncoding.DecodeString(sig)
			if ok && err == nil && hmac.Equal(got, expected) {
				valid = true
			}
		}
	}
	return valid
}

// Only the selected adapter can authenticate a request. Where a timestamped
// signature is supplied, do not fall back to a weaker convenience header.
func Verify(adapter, secret string, headers http.Header, body []byte, now time.Time) bool {
	if secret == "" {
		return false
	}
	mac := webhookMAC(secret, body)
	hexHeader := func(key, prefix string) bool {
		v, ok := strings.CutPrefix(headers.Get(key), prefix)
		return ok && webhookHexEqual(v, mac)
	}
	switch adapter {
	case "standard":
		if headers.Get("webhook-signature") != "" || headers.Get("webhook-timestamp") != "" {
			return verifyStandardHeaders(standardKey(secret), headers, body, now)
		}
		if headers.Get("X-Skiff-Signature-256") != "" {
			return hexHeader("X-Skiff-Signature-256", "sha256=")
		}
		if headers.Get("X-Skiff-Signature") != "" {
			return hexHeader("X-Skiff-Signature", "sha256=")
		}
		return false
	case "github":
		return hexHeader("X-Hub-Signature-256", "sha256=")
	case "gitlab":
		return hmac.Equal([]byte(headers.Get("X-Gitlab-Token")), []byte(secret))
	case "sentry":
		return hexHeader("Sentry-Hook-Signature", "")
	case "linear":
		return hexHeader("Linear-Signature", "")
	case "pagerduty":
		valid := false
		for _, part := range strings.Split(strings.Join(headers.Values("X-PagerDuty-Signature"), ","), ",") {
			sig, ok := strings.CutPrefix(strings.TrimSpace(part), "v1=")
			if ok && webhookHexEqual(sig, mac) {
				valid = true
			}
		}
		return valid
	case "stripe":
		var ts string
		var signatures []string
		for _, part := range strings.Split(strings.Join(headers.Values("Stripe-Signature"), ","), ",") {
			key, value, _ := strings.Cut(strings.TrimSpace(part), "=")
			switch key {
			case "t":
				if ts != "" {
					return false
				}
				ts = value
			case "v1":
				signatures = append(signatures, value)
			}
		}
		if !webhookTimestamp(ts, now) {
			return false
		}
		expected := webhookMAC(secret, append([]byte(ts+"."), body...))
		valid := false
		for _, sig := range signatures {
			if webhookHexEqual(sig, expected) {
				valid = true
			}
		}
		return valid
	default:
		return false
	}
}

func SampleHeaders(adapter, secret, delivery string, body []byte, now time.Time) http.Header {
	h := make(http.Header)
	h.Set("X-Skiff-Delivery-Id", delivery)
	ts := strconv.FormatInt(now.Unix(), 10)
	sig := Hex(secret, body)
	switch adapter {
	case "standard":
		h.Set("webhook-id", delivery)
		h.Set("webhook-timestamp", ts)
		h.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(webhookMAC(standardKey(secret), append([]byte(delivery+"."+ts+"."), body...))))
	case "github":
		h.Set("X-Hub-Signature-256", "sha256="+sig)
	case "gitlab":
		h.Set("X-Gitlab-Token", secret)
	case "sentry":
		h.Set("Sentry-Hook-Signature", sig)
	case "linear":
		h.Set("Linear-Signature", sig)
	case "pagerduty":
		h.Set("X-PagerDuty-Signature", "v1="+sig)
	case "stripe":
		h.Set("Stripe-Signature", "t="+ts+",v1="+Hex(secret, append([]byte(ts+"."), body...)))
	}
	return h
}

// VerifyLegacy also accepts the token originally issued for the standard adapter.
// Presence of any signature always selects full signature verification.
func VerifyLegacy(adapter, secret string, headers http.Header, body []byte, now time.Time) bool {
	if adapter == "standard" && secret != "" && headers.Get("webhook-signature") == "" && headers.Get("webhook-timestamp") == "" && headers.Get("X-Skiff-Signature") == "" && headers.Get("X-Skiff-Signature-256") == "" {
		return hmac.Equal([]byte(headers.Get("X-Webhook-Token")), []byte(secret))
	}
	if adapter == "standard" && secret != "" && headers.Get("webhook-signature") != "" && standardKey(secret) != secret &&
		verifyStandardHeaders(secret, headers, body, now) {
		return true
	}
	return Verify(adapter, secret, headers, body, now)
}
