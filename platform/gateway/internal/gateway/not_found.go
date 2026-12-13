package gateway

import (
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// notFoundRedirect never derives a target or query from untrusted request data.
// Suppress a redirect when the configured page itself is missing, even if an
// upstream or host alias reports the failure, to prevent a redirect loop.
func notFoundRedirect(request *http.Request, pageURL string) string {
	if pageURL == "" || !isDocumentNavigation(request) {
		return ""
	}
	page, err := url.Parse(pageURL)
	if err != nil || strings.TrimRight(page.Path, "/") == strings.TrimRight(request.URL.Path, "/") {
		return ""
	}
	return pageURL
}

func (g *Gateway) notFoundTarget(request *http.Request) string {
	target := notFoundRedirect(request, g.config.Server.NotFoundPageURL)
	if target != "" && g.notFoundProbe.Available(request.Context(), target) {
		return target
	}
	return ""
}

func (g *Gateway) writeNotFound(writer http.ResponseWriter, request *http.Request, code, message, requestID string) int {
	if target := g.notFoundTarget(request); target != "" {
		writer.Header().Set("Cache-Control", "no-store")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(writer, request, target, http.StatusFound)
		return http.StatusFound
	}
	writeNotFound(writer, request, code, message, requestID)
	return http.StatusNotFound
}

func writeNotFound(writer http.ResponseWriter, request *http.Request, code, message, requestID string) {
	// Pages belong to the external frontend. Preserve the API error contract
	// for every client, including browser navigation when no page is available.
	body, _ := json.Marshal(map[string]string{"error": code, "message": message, "request_id": requestID})
	body = append(body, '\n')
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Content-Length", strconv.Itoa(len(body)))
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Referrer-Policy", "no-referrer")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(http.StatusNotFound)
	if request.Method != http.MethodHead {
		_, _ = writer.Write(body)
	}
}

func isDocumentNavigation(request *http.Request) bool {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		return false
	}

	destination := strings.ToLower(strings.TrimSpace(request.Header.Get("Sec-Fetch-Dest")))
	if destination != "" && destination != "document" {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(request.Header.Get("Sec-Fetch-Mode")))
	if mode != "" && mode != "navigate" {
		return false
	}
	return acceptsHTML(request.Header.Values("Accept"))
}

func acceptsHTML(values []string) bool {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			mediaType, parameters, err := mime.ParseMediaType(strings.TrimSpace(part))
			if err != nil || (mediaType != "text/html" && mediaType != "application/xhtml+xml") {
				continue
			}
			if quality, ok := parameters["q"]; ok {
				parsed, err := strconv.ParseFloat(quality, 64)
				if err != nil || parsed <= 0 {
					continue
				}
			}
			return true
		}
	}
	return false
}
