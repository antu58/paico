package protocol

import "net/http"

// ClientHint is an untrusted copy preference, never an identity or capability.
func ClientHint(headers http.Header) string {
	if values := headers.Values("X-Skiff-Client"); len(values) == 1 {
		switch values[0] {
		case "desktop", "ios", "android", "web":
			return values[0]
		}
	}
	return "web"
}
