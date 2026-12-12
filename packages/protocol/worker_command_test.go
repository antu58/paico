package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestWorkerCommandAckTransport(t *testing.T) {
	ack := Message{Type: WorkerCommandAck, WorkerID: "worker", CommandID: "command", DecisionID: "decision"}
	body, err := json.Marshal(ack)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{`"type":"worker_command_ack"`, `"command_id":"command"`, `"decision_id":"decision"`} {
		if !strings.Contains(string(body), field) {
			t.Fatalf("missing %s: %s", field, body)
		}
	}
	var decoded Message
	if err := json.Unmarshal(body, &decoded); err != nil || decoded.Type != ack.Type || decoded.CommandID != ack.CommandID || decoded.DecisionID != ack.DecisionID || decoded.WorkerID != ack.WorkerID {
		t.Fatalf("ACK transport: %+v %v", decoded, err)
	}
	body, err = json.Marshal(Message{Type: "heartbeat"})
	if err != nil || strings.Contains(string(body), "allowed_repos") || strings.Contains(string(body), "command_id") || strings.Contains(string(body), "decision_id") {
		t.Fatalf("unused fields must be omitted: %s %v", body, err)
	}
	var cancel Message
	err = json.Unmarshal([]byte(`{"type":"worker_cancel","worker_id":"worker","command_id":"cancel","decision_id":"decision","path":"/fixture/project"}`), &cancel)
	if err != nil || cancel.Type != WorkerCancel || cancel.Job != nil || cancel.CommandID != "cancel" || cancel.DecisionID != "decision" || cancel.Path != "/fixture/project" {
		t.Fatalf("minimal cancel transport: %+v %v", cancel, err)
	}
}
