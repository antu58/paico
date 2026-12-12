package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagedRelayUsesCurrentBearer(t *testing.T) {
	seen := make(chan string, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen <- r.Header.Get("Authorization")
		w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tokens := newTokenSource("first-token")
	base, key, stop, err := managedRelay(ctx, config{Server: upstream.URL, NodeID: "test"}, tokens)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	for _, want := range []string{"first-token", "rotated-token"} {
		tokens.set(want)
		req, _ := http.NewRequest("POST", base+"/chat/completions", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+key)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != 200 || <-seen != "Bearer "+want {
			t.Fatal("stale relay bearer")
		}
	}
	req, _ := http.NewRequest("GET", base+"/models", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != 401 {
		t.Fatal("relay accepted missing capability")
	}
	res.Body.Close()
}
