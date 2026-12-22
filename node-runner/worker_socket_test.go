package main

import (
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func testConnection(ws *websocket.Conn) *connection {
	return &connection{Connection: host.NewConnection(ws, "", ""), starts: &sync.Map{}}
}

func workerSocket(t *testing.T) (*connection, <-chan protocol.Message) {
	t.Helper()
	received := make(chan protocol.Message, 32)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var m protocol.Message
			if ws.ReadJSON(&m) != nil {
				return
			}
			received <- m
		}
	}))
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close(); <-done; srv.Close() })
	return testConnection(ws), received
}
