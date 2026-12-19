// Local queue acceptance's synthetic desktop device. It acknowledges dispatch
// and reports one running task without executing commands or touching files.
package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func main() {
	if len(os.Args) != 3 || !strings.HasPrefix(os.Args[1], "http://127.0.0.1:") {
		log.Fatal("a loopback gateway URL and test user ID are required")
	}
	token := os.Getenv("SKIFF_TEST_TOKEN")
	if token == "" {
		log.Fatal("missing test token")
	}
	header := http.Header{"Authorization": {"Bearer " + token}}
	socket, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(os.Args[1], "http")+"/ws/node", header)
	if err != nil {
		log.Fatalf("device connection failed: %v", err)
	}
	defer socket.Close()
	write := func(m protocol.Message) {
		if err := socket.WriteJSON(m); err != nil {
			log.Fatal(err)
		}
	}
	write(protocol.Message{Type: "register", NodeVersion: protocol.NodeVersion{ProtocolVersion: protocol.NodeProtocol, ClientVersion: "1.0.2"}, UserID: os.Args[2], NodeID: "queue-test-device",
		Name: "Queue test desktop", Engines: []string{"codex"},
		DetectedEngines: &[]string{"codex"}, AgentProbes: &[]protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true, Available: true}},
		Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true,
			MCPCapabilities: json.RawMessage("[]")}})
	var registered protocol.Message
	if err := socket.ReadJSON(&registered); err != nil || registered.Type != "registered" {
		log.Fatal("device registration failed")
	}
	fmt.Println("READY")
	frames := make(chan protocol.Message, 16)
	go func() {
		defer close(frames)
		for {
			var msg protocol.Message
			if err := socket.ReadJSON(&msg); err != nil {
				return
			}
			frames <- msg
		}
	}()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	active := []string{}
	for {
		select {
		case <-ticker.C:
			write(protocol.Message{Type: "heartbeat", ActiveWorkerIDs: &active})
		case msg, ok := <-frames:
			if !ok {
				return
			}
			switch msg.Type {
			case "dispatch":
				if msg.Job != nil {
					id := msg.Job.ID
					active = append(active, id)
					if msg.CommandID != "" {
						write(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: id, CommandID: msg.CommandID})
					}
					write(protocol.Message{Type: protocol.WorkerRunning, WorkerID: id})
				}
			case "worker_cancel":
				if msg.CommandID != "" {
					write(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: msg.WorkerID, CommandID: msg.CommandID})
				}
				active = []string{}
			}
		}
	}
}
