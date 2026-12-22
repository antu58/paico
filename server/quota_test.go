package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestQuotaHTTPError(t *testing.T) {
	s := cloudStorage{UsedBytes: 90, QuotaBytes: 100}
	h := func(incoming int64) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !allowsStorage(s, incoming) {
				panic(quotaExceeded{s})
			}
			w.WriteHeader(204)
		})).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
		return w
	}
	if w := h(10); w.Code != 204 {
		t.Fatalf("exact boundary rejected: %s", w.Body.String())
	}
	w := h(11)
	if w.Code != 413 {
		t.Fatalf("expected 413, got %d", w.Code)
	}
	var body struct {
		Code  string `json:"code"`
		Error string `json:"error"`
		cloudStorage
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Code != quotaExceededCode || body.cloudStorage != s || body.Error == "" {
		t.Fatalf("invalid quota response %s (%v)", w.Body.String(), err)
	}
}
