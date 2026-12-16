package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestInventoryRevalidatesAndRecoversWithFullResponse(t *testing.T) {
	n := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		tag := r.Header.Get("If-None-Match")
		if (n == 1 || n == 4) != (tag == "") {
			t.Errorf("unexpected validator at step %d", n)
		}
		switch n {
		case 1, 4:
			w.Header().Set("ETag", `"v1"`)
			w.Write([]byte("{}"))
		case 2:
			w.WriteHeader(304)
		case 3:
			w.WriteHeader(503)
		}
	}))
	defer server.Close()
	tag := ""
	for step := 1; step <= 4; step++ {
		users, next, err := fetchSharedUsers(context.Background(), server.URL, "fixture", tag)
		if (err != nil) != (step == 3) || (users == nil) != (step == 2 || step == 3) || (next == "") != (step == 3) {
			t.Fatalf("step %d", step)
		}
		tag = next
	}
}
