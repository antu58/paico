package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDecodeLimitedJSONRejectsOversizedBody(t *testing.T) {
	var payload map[string]any
	err := decodeLimitedJSON(strings.NewReader(`{"ok":true}`), &payload, 4)
	if err == nil || !strings.Contains(err.Error(), "exceeds 4 bytes") {
		t.Fatalf("error = %v, want body size error", err)
	}
}

func TestDecodeLimitedJSONRejectsDuplicateExternalFields(t *testing.T) {
	t.Parallel()
	var payload map[string]any
	err := decodeLimitedJSON(strings.NewReader(`{"access_token":"first","access_token":"second"}`), &payload, 1024)
	if err == nil || !strings.Contains(err.Error(), "duplicate json field") {
		t.Fatalf("error = %v, want duplicate external field rejection", err)
	}
}

func TestDecodeJSONRequestRejectsDuplicateFieldsAtAnyDepth(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"name":"first","name":"second"}`,
		`{"profile":{"name":"first","name":"second"}}`,
		`{"items":[{"id":"first","id":"second"}]}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "http://identity.test/", strings.NewReader(body))
		response := httptest.NewRecorder()
		var payload map[string]any
		err := decodeJSONRequest(response, request, &payload)
		if err == nil || !strings.Contains(err.Error(), "duplicate json field") {
			t.Fatalf("body %s error = %v, want duplicate field rejection", body, err)
		}
	}
}

func TestRejectDuplicateParameters(t *testing.T) {
	t.Parallel()
	if err := rejectDuplicateParameters(url.Values{"client_id": {"first", "second"}}); err == nil || !strings.Contains(err.Error(), "must not be repeated") {
		t.Fatalf("duplicate parameters error = %v", err)
	}
	if err := rejectDuplicateParameters(url.Values{"resource": {"https://api.example.com"}}); err != nil {
		t.Fatalf("single parameter rejected: %v", err)
	}
}

func TestRejectUnknownJSONFields(t *testing.T) {
	t.Parallel()
	raw := map[string]json.RawMessage{
		"name":    json.RawMessage(`"allowed"`),
		"unknown": json.RawMessage(`true`),
	}
	if err := rejectUnknownJSONFields(raw, "name"); err == nil || !strings.Contains(err.Error(), "unknown json field") {
		t.Fatalf("unknown field error = %v", err)
	}
	delete(raw, "unknown")
	if err := rejectUnknownJSONFields(raw, "name"); err != nil {
		t.Fatalf("known field rejected: %v", err)
	}
}

func TestDecodeOptionalJSONUsesStrictDecoder(t *testing.T) {
	t.Parallel()
	for _, body := range []string{
		`{"force":true,"force":false}`,
		`{"unknown":true}`,
		`{"force":true}{"force":false}`,
	} {
		request := httptest.NewRequest(http.MethodPost, "http://identity.test/admin/signing-keys/key/disable", strings.NewReader(body))
		var payload struct {
			Force bool `json:"force"`
		}
		if err := decodeOptionalJSON(request, &payload); err == nil {
			t.Fatalf("body %s was accepted", body)
		}
	}
}

func TestDoExternalJSONRetriesOnlySafeMethods(t *testing.T) {
	getAttempts := 0
	postAttempts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			getAttempts++
			if getAttempts == 1 {
				http.Error(w, "try again", http.StatusBadGateway)
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		case http.MethodPost:
			postAttempts++
			http.Error(w, "no retry", http.StatusBadGateway)
		}
	}))
	defer server.Close()

	client := newExternalHTTPClientWithPolicy(time.Second, true)
	var getPayload map[string]bool
	getRequest, err := http.NewRequest(http.MethodGet, server.URL, nil)
	if err != nil {
		t.Fatalf("create get request: %v", err)
	}
	if err := doExternalJSON(client, getRequest, &getPayload, externalRequestOptions{Retry: true}); err != nil {
		t.Fatalf("doExternalJSON GET error = %v", err)
	}
	if getAttempts != 2 || !getPayload["ok"] {
		t.Fatalf("GET attempts = %d payload = %v, want one retry and ok payload", getAttempts, getPayload)
	}

	var postPayload map[string]bool
	postRequest, err := http.NewRequest(http.MethodPost, server.URL, strings.NewReader("payload"))
	if err != nil {
		t.Fatalf("create post request: %v", err)
	}
	err = doExternalJSON(client, postRequest, &postPayload, externalRequestOptions{Retry: true})
	if err == nil {
		t.Fatal("expected POST error")
	}
	if postAttempts != 1 {
		t.Fatalf("POST attempts = %d, want no retry", postAttempts)
	}
}

func TestExternalHTTPClientRejectsPrivateTargets(t *testing.T) {
	client := newExternalHTTPClient(time.Second)
	request, err := http.NewRequest(http.MethodGet, "https://127.0.0.1:1/private", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	_, err = client.Do(request)
	if err == nil || !strings.Contains(err.Error(), "public address") {
		t.Fatalf("error = %v, want private destination rejection", err)
	}
}

func TestExternalHTTPClientRejectsPlainHTTP(t *testing.T) {
	client := newExternalHTTPClient(time.Second)
	request, err := http.NewRequest(http.MethodGet, "http://8.8.8.8/external", nil)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	_, err = client.Do(request)
	if err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("error = %v, want HTTPS enforcement", err)
	}
}
