package main

import (
	"net/http"
	"testing"
)

func TestDataServerHasNoAbsoluteResponseDeadline(t *testing.T) {
	server := newDataServer(":0", http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if server.WriteTimeout != 0 {
		t.Fatalf("data plane WriteTimeout must stay disabled for long active streams, got %s", server.WriteTimeout)
	}
	if server.ReadTimeout != 0 {
		t.Fatalf("data plane ReadTimeout must stay disabled for long active uploads, got %s", server.ReadTimeout)
	}
}
