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

	"github.com/antu58/paico/packages/filerecv"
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
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true, Available: true, Managed: true, SupportsChat: true, Status: "ready", Version: "0.180.0", Models: []protocol.AgentModelCapability{{ID: "fixture", SupportedThinkingLevels: []string{"medium"}}}}}
	conn, reply, err := host.Dial(ctx, os.Args[1], in.Text(), protocol.Message{NodeVersion: protocol.NodeVersion{ClientVersion: "1.0.2", BuildNumber: 1}, UserID: os.Args[2], NodeID: node, Name: "Test desktop", HostProtocol: protocol.HostProtocol, NativeExecution: true, ChatUploads: true, SessionCache: true, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}})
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
	_ = conn.Run(ctx, host.Loop{Handle: uploadHandler(conn, k, host.SessionStore{State: root, Service: os.Args[1], User: os.Args[2], Node: node}), Initial: protocol.Message{AgentProbes: &probes}, Dispatch: func(j protocol.Job) {
		_ = conn.StartWorker(j.ID, "", "")
	}, Accept: func(m protocol.Message) error {
		if m.Type != protocol.WorkerCancel {
			return errors.New("unexpected resume")
		}
		conn.CancelWorker(m.WorkerID)
		return conn.Send(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: m.WorkerID, CommandID: m.CommandID})
	}})
}

func infer(ctx context.Context, d protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
	var in struct{ Message, Purpose string }
	if err := json.Unmarshal(d.Input, &in); err != nil {
		return "", err
	}
	if in.Purpose != "" {
		return `{"soul":"Loopback Pai","description_zh":"隔离验收","description_en":"Loopback","skill_ids":[],"mcp_server_ids":[]}`, nil
	}
	switch in.Message {
	case "SKIFF_QUEUE_TEST_DISPATCH":
		r, err := tool(protocol.ToolCallPayload{OperationID: fmt.Sprintf("%x", sha256.Sum256([]byte(d.MessageID))), Tool: "dispatch_worker", Args: json.RawMessage(`{"task":"SKIFF_QUEUE_BACKGROUND_TASK","node_id":"queue-test-device"}`)})
		if err != nil || !r.OK {
			return "", errors.New("dispatch rejected")
		}
		return "Dispatched", nil
	case "SKIFF_QUEUE_LONG_ALPHA", "SKIFF_QUEUE_LONG_ALPHA again", "SKIFF_QUEUE_LONG_BRAVO":
		word := "Alpha"
		if strings.HasSuffix(in.Message, "BRAVO") {
			word = "Bravo"
		}
		stream(word + " partial reply")
		<-ctx.Done()
		return "", ctx.Err()
	case "SKIFF_QUEUE_SHORT", "SKIFF_QUEUE_SHORT_AFTER_STOP":
		return "Short reply completed.", nil
	case "test model failure":
		return "", errors.New("fixture failure")
	case "ATTACHMENT_FOLLOWUP":
		for _, row := range d.History {
			if strings.Contains(string(row), "note.txt") && strings.Contains(string(row), "pixel.png") {
				return "history-ok", nil
			}
		}
		return "", errors.New("missing previous attachment metadata")
	}
	if len(d.Resources) > 0 {
		data, err := json.Marshal(d.Resources)
		return string(data), err
	}
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-time.After(2 * time.Second):
		return "普通聊天测试回复：" + in.Message, nil
	}
}

// Core serializes uploads per owner. Keep each test copy inside the disposable
// host's real session cache and return a receipt only after digest verification.
func uploadHandler(conn *host.Connection, k *host.Kernel, store host.SessionStore) func(protocol.Message) bool {
	var rx *filerecv.Receiver
	return func(m protocol.Message) bool {
		if m.Type != protocol.ResourceRequest {
			// This synthetic host never installs skills on disk.
			return k.Handle(m) || m.Type == "retire_skill" && m.UserID == store.User
		}
		out := protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Error: "INTERRUPTED"}
		q, tr := m.Resource, m.Transfer
		switch {
		case tr == nil:
			if size, err := store.Cache(m); err == nil {
				q.SizeBytes = size
				out.Resource, out.Error = q, ""
			}
		case q == nil || tr.TargetNodeID != node || tr.ChatSessionID != m.SessionID || !filerecv.Valid(*tr):
		case q.Op == "begin" && rx == nil:
			dir, err := store.Directory(tr.ChatBotID, tr.ChatSessionID, tr.ChatCacheID, true, tr.ID)
			if err == nil {
				if rx, err = filerecv.Open(dir, *tr); err == nil {
					out.Error = ""
				}
			}
		case rx != nil && rx.Matches(*tr):
			switch q.Op {
			case "write":
				if q.Offset == rx.Written() && rx.WriteChunk(m.Data) == nil {
					out.Resource, out.Error = &protocol.ResourceRPC{Offset: rx.Written()}, ""
				}
			case "commit", "abort":
				if q.Op == "abort" {
					out.Error = ""
				} else if saved, err := rx.Publish(false); err == nil && rx.Verified() {
					tr.SavedPath = saved
					out.Transfer, out.Error = tr, ""
				}
				rx.Close()
				rx = nil
			}
		}
		_ = conn.Send(out)
		return true
	}
}
