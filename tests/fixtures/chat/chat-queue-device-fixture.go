// Disposable loopback Host v1: real WS, assignment and admission, synthetic
// replies and Worker status. Never launches a CLI or executes a received job.
package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

const node = "queue-test-device"

func main() {
	if len(os.Args) != 3 || !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(os.Args[1]) {
		log.Fatal("a loopback gateway URL and test user ID are required")
	}
	in := bufio.NewScanner(os.Stdin)
	if !in.Scan() || in.Text() == "" {
		log.Fatal("test login required")
	}
	ctx := context.Background()
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true, Available: true, Managed: true, SupportsChat: true, Status: "ready", Version: "0.117.0"}}
	conn, reply, err := host.Dial(ctx, os.Args[1], in.Text(), protocol.Message{NodeVersion: protocol.NodeVersion{ClientVersion: "1.0.2", BuildNumber: 1}, UserID: os.Args[2], NodeID: node, Name: "Test desktop", HostProtocol: protocol.HostProtocol, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}})
	if err != nil {
		log.Fatal("device registration failed")
	}
	defer conn.Close()
	root, err := os.Getwd()
	if err != nil {
		log.Fatal(err)
	}
	k, err := host.NewKernel(ctx, root, os.Args[1], os.Args[2], node, reply.ConnectionID, host.Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: infer}, conn.Send)
	if err != nil {
		log.Fatal(err)
	}
	defer k.Close()
	go func() { in.Scan(); conn.Close() }()
	fmt.Println(node)
	_ = conn.Run(ctx, host.Loop{Handle: k.Handle, Initial: protocol.Message{AgentProbes: &probes}, Dispatch: func(j protocol.Job, _ *protocol.SecretBox) {
		_ = conn.StartWorker(j.ID, "", "")
	}, Accept: func(m protocol.Message) error {
		if m.Type != protocol.WorkerCancel {
			return errors.New("unexpected resume")
		}
		conn.CancelWorker(m.WorkerID)
		return conn.Send(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: m.WorkerID, CommandID: m.CommandID})
	}})
}

func infer(ctx context.Context, d protocol.TurnStartPayload, _ string, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []host.Change, error) {
	var in struct{ Message string }
	if err := json.Unmarshal(d.Input, &in); err != nil {
		return "", nil, err
	}
	switch in.Message {
	case "SKIFF_QUEUE_TEST_DISPATCH":
		r, err := tool(protocol.ToolCallPayload{OperationID: fmt.Sprintf("%x", sha256.Sum256([]byte(d.MessageID))), Tool: "dispatch_worker", Args: json.RawMessage(`{"task":"SKIFF_QUEUE_BACKGROUND_TASK","node_id":"queue-test-device","engine":"codex"}`)})
		if err != nil || !r.OK {
			return "", nil, errors.New("dispatch rejected")
		}
		return "Dispatched", nil, nil
	case "SKIFF_QUEUE_LONG_ALPHA", "SKIFF_QUEUE_LONG_ALPHA again", "SKIFF_QUEUE_LONG_BRAVO":
		word := "Alpha"
		if strings.HasSuffix(in.Message, "BRAVO") {
			word = "Bravo"
		}
		stream(word + " partial reply")
		<-ctx.Done()
		return "", nil, ctx.Err()
	case "SKIFF_QUEUE_SHORT", "SKIFF_QUEUE_SHORT_AFTER_STOP":
		return "Short reply completed.", nil, nil
	case "test model failure":
		return "", nil, errors.New("fixture failure")
	case "ATTACHMENT_FOLLOWUP":
		for _, row := range d.History {
			if strings.Contains(string(row), "note.txt") && strings.Contains(string(row), "pixel.png") {
				return "history-ok", nil, nil
			}
		}
		return "", nil, errors.New("missing previous attachment metadata")
	}
	if len(d.Resources) > 0 {
		data, err := json.Marshal(d.Resources)
		return string(data), nil, err
	}
	select {
	case <-ctx.Done():
		return "", nil, ctx.Err()
	case <-time.After(2 * time.Second):
		return "普通聊天测试回复：" + in.Message, nil, nil
	}
}
