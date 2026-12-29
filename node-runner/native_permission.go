package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Only managed binaries with a supported bidirectional transport may advertise
// modes. The first choice matches the pre-permissions execution path.
func (e engine) permissionModes(ctx context.Context, version string) []protocol.PermissionMode {
	if !stableVersion.MatchString(version) || e.managed != "codex" && e.managed != "claude" {
		return nil
	}
	dir, err := os.MkdirTemp("", "paico-permission-probe-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(dir)
	probe := engine{Executable: e.Executable, script: e.script, home: dir}
	if e.managed == "codex" {
		if older(version, "0.180.0") {
			return nil
		}
		help, err := managedCommand(ctx, probe, "app-server", "--help")
		if err != nil || !strings.Contains(help, "--listen") || !strings.Contains(help, "stdio://") {
			return nil
		}
		return []protocol.PermissionMode{
			{Key: "danger-full-access", Label: "完全访问", LabelEN: "Full access", Default: true},
			{Key: "read-only", Label: "只读，越界请求批准", LabelEN: "Read only, ask for more"},
			{Key: "workspace-write", Label: "允许工作区编辑", LabelEN: "Workspace write"},
		}
	}
	if older(version, "2.1.100") {
		return nil
	}
	help, err := managedCommand(ctx, probe, "--permission-prompt-tool", "stdio", "--help")
	if err != nil {
		return nil
	}
	for _, flag := range []string{"--permission-mode", "acceptEdits", "default", "--dangerously-skip-permissions", "--input-format", "stream-json"} {
		if !strings.Contains(help, flag) {
			return nil
		}
	}
	return []protocol.PermissionMode{
		{Key: "bypassPermissions", Label: "完全访问", LabelEN: "Full access", Default: true},
		{Key: "default", Label: "请求批准", LabelEN: "Ask for approval"},
		{Key: "acceptEdits", Label: "接受编辑", LabelEN: "Accept edits"},
	}
}

func (c *connection) requestPermission(ctx context.Context, worker, decision, detail string, turn bool) (bool, error) {
	wait, cancel := context.WithTimeout(ctx, protocol.LivePermissionTimeout)
	defer cancel()
	if err := wait.Err(); err != nil {
		return false, err
	}
	deadline, _ := wait.Deadline()
	var nonce [16]byte
	rand.Read(nonce[:])
	request := hex.EncodeToString(nonce[:])
	key := worker + request
	answer := make(chan bool, 1)
	c.permissions.Store(key, answer)
	defer c.permissions.Delete(key)
	allow := protocol.WorkerOption{ID: "allow", Label: "允许本次", LabelEN: "Allow once", Style: "primary"}
	if turn {
		allow.Label, allow.LabelEN = "允许本轮", "Allow this turn"
	}
	q := &protocol.WorkerQuestionPayload{Kind: "permission", Title: "权限申请", Summary: detail, LiveRequest: request, ExpiresAt: deadline.UTC(),
		Options: []protocol.WorkerOption{allow, {ID: "deny", Label: "拒绝", LabelEN: "Deny", Style: "secondary"}}}
	if err := c.SendWorker(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: worker, DecisionID: decision, Question: q}); err != nil {
		return false, err
	}
	select {
	case <-wait.Done():
		return false, wait.Err()
	case ok := <-answer:
		return ok, wait.Err()
	}
}

func (c *connection) answerPermission(m protocol.Message) {
	if ch, ok := c.permissions.LoadAndDelete(m.WorkerID + m.RequestID); ok {
		ch.(chan bool) <- m.Status == "allow"
	}
}

// Protocol input is private. Forward only ordinary worker events through the
// existing redactor, never the control frames or a replayable permission.
type nativeSession struct {
	ctx         context.Context
	cancel      context.CancelFunc
	job         protocol.Job
	prompt      string
	ask         func(context.Context, string, bool) (bool, error)
	stdin       io.WriteCloser
	stdout      io.ReadCloser
	childOutput *os.File
	events      io.Writer
}

func (s *nativeSession) pipes(cmd *exec.Cmd) error {
	s.events, cmd.Stdout, cmd.Stdin = cmd.Stdout, nil, nil
	var err error
	s.stdin, err = cmd.StdinPipe()
	if err != nil {
		return err
	}
	// Own the read end. Cmd.Wait may now observe exit during a permission
	// request without closing a pipe whose final records are still buffered.
	s.stdout, s.childOutput, err = os.Pipe()
	if err != nil {
		s.stdin.Close()
		return err
	}
	cmd.Stdout = s.childOutput
	return nil
}
func (s *nativeSession) close() {
	s.stdin.Close()
	s.stdout.Close()
	s.childOutput.Close()
}

func (s *nativeSession) run(cmd *exec.Cmd) error {
	s.childOutput.Close()
	live, cancel := context.WithCancel(s.ctx)
	defer cancel()
	exit := make(chan error, 1)
	go func() {
		err := cmd.Wait()
		cancel() // A process that exited can no longer receive an answer.
		exit <- err
	}()
	stop := context.AfterFunc(s.ctx, s.close)
	defer stop()
	scan := bufio.NewScanner(s.stdout)
	scan.Buffer(make([]byte, 4096), 8<<20)
	in := json.NewEncoder(s.stdin)
	var err error
	if s.job.Engine == "codex" {
		err = s.codex(live, &codexRPC{in: in, out: scan}, cmd.Dir)
	} else {
		err = s.claude(live, in, scan)
	}
	s.stdin.Close()
	// A server ignoring EOF must not outlive cancellation or a failed RPC.
	reap := time.AfterFunc(2*time.Second, s.cancel)
	defer reap.Stop()
	if err != nil {
		s.cancel()
	} else {
		_, _ = io.Copy(io.Discard, s.stdout)
	}
	return errors.Join(err, <-exit)
}

type object = map[string]any

var errNative = errors.New("native permission protocol failed")

func (s *nativeSession) claude(live context.Context, in *json.Encoder, scan *bufio.Scanner) error {
	if in.Encode(object{"type": "user", "message": object{"role": "user", "content": s.prompt}}) != nil {
		return errNative
	}
	for scan.Scan() {
		var frame struct {
			Type    string
			ID      string `json:"request_id"`
			Request struct {
				Subtype string
				Tool    string `json:"tool_name"`
				Input   json.RawMessage
			}
		}
		if json.Unmarshal(scan.Bytes(), &frame) != nil {
			return errNative
		}
		if frame.Type != "control_request" {
			if _, err := s.events.Write(append(scan.Bytes(), '\n')); err != nil {
				return err
			}
			if frame.Type == "result" {
				return nil
			}
			continue
		}
		r := frame.Request
		if frame.ID == "" || r.Subtype != "can_use_tool" || r.Tool == "" || len(r.Input) == 0 {
			return errNative
		}
		ok, err := s.ask(live, "Claude Code · "+r.Tool+" "+string(r.Input), false)
		if err != nil {
			return err
		}
		result := object{"behavior": "deny", "message": "Approval denied by owner."}
		if ok {
			result = object{"behavior": "allow", "updatedInput": r.Input}
		}
		if in.Encode(object{"type": "control_response", "response": object{"subtype": "success", "request_id": frame.ID, "response": result}}) != nil {
			return errNative
		}
	}
	return errNative
}

func (s *nativeSession) codex(live context.Context, rpc *codexRPC, cwd string) error {
	var init json.RawMessage
	if rpc.call("initialize", object{"clientInfo": object{"name": "paico", "version": "1.0.0"}, "capabilities": object{"experimentalApi": true}}, &init) != nil || rpc.in.Encode(object{"method": "initialized"}) != nil {
		return errNative
	}
	j := s.job
	method := "thread/start"
	params := object{"approvalPolicy": "on-request", "approvalsReviewer": "user", "sandbox": j.Permission, "cwd": cwd, "serviceTier": "default"}
	if j.SessionRef != "" {
		method = "thread/resume"
		params["threadId"] = j.SessionRef
	}
	if j.Model != "" {
		params["model"] = j.Model
	}
	if j.Provider != "" {
		params["modelProvider"] = j.Provider
	}
	if protocol.ModelSpeed(j.Speed) == "fast" {
		params["serviceTier"] = "fast"
	}
	var start struct {
		Thread                            struct{ ID string }
		ApprovalPolicy, ApprovalsReviewer string
		Sandbox                           struct{ Type string }
	}
	expected := map[string]string{"read-only": "readOnly", "workspace-write": "workspaceWrite"}[j.Permission]
	if rpc.call(method, params, &start) != nil || start.Thread.ID == "" || j.SessionRef != "" && start.Thread.ID != j.SessionRef ||
		start.ApprovalPolicy != "on-request" || start.ApprovalsReviewer != "user" || start.Sandbox.Type != expected {
		return errNative
	}
	events := json.NewEncoder(s.events)
	if events.Encode(object{"type": "thread.started", "thread_id": start.Thread.ID}) != nil {
		return errNative
	}
	turn := object{"threadId": start.Thread.ID, "input": []object{{"type": "text", "text": s.prompt, "text_elements": []string{}}}}
	if effort := codexThinking(j.Thinking); effort != "" {
		turn["effort"] = effort
	}
	var active struct{ Turn struct{ ID string } }
	if rpc.call("turn/start", turn, &active) != nil || active.Turn.ID == "" {
		return errNative
	}
	files := map[string][]string{}
	var usage object
	for rpc.out.Scan() {
		var f struct {
			ID     json.RawMessage
			Method string
			Params struct {
				ThreadID, TurnID, ItemID, Command, Cwd, GrantRoot string
				Permissions, NetworkApprovalContext               json.RawMessage
				Item                                              object
				Turn                                              struct{ ID, Status string }
				TokenUsage                                        struct {
					Last struct{ InputTokens, CachedInputTokens, OutputTokens int64 }
				}
			}
		}
		if json.Unmarshal(rpc.out.Bytes(), &f) != nil {
			return errNative
		}
		p := f.Params
		if len(f.ID) > 0 {
			if p.ThreadID != start.Thread.ID || p.TurnID != active.Turn.ID {
				return errNative
			}
			var detail string
			switch f.Method {
			case "item/commandExecution/requestApproval":
				if p.Command != "" {
					detail = "Codex · 命令 / Command: " + p.Command + " · " + p.Cwd
				}
				if len(p.NetworkApprovalContext) > 0 && string(p.NetworkApprovalContext) != "null" {
					detail += " · " + string(p.NetworkApprovalContext)
				}
			case "item/fileChange/requestApproval":
				paths := strings.Join(files[p.ItemID], ", ")
				if paths != "" || p.GrantRoot != "" {
					detail = "Codex · 编辑 / Edit: " + paths + " " + p.GrantRoot
				}
			case "item/permissions/requestApproval":
				if len(p.Permissions) > 0 {
					detail = "Codex · 权限 / Permissions: " + string(p.Permissions) + " · " + p.Cwd
				}
			default:
				return errNative
			}
			allow := false
			if detail != "" {
				var err error
				allow, err = s.ask(live, detail, f.Method == "item/permissions/requestApproval")
				if err != nil {
					return err
				}
			}
			result := object{"decision": "decline"}
			if allow {
				result["decision"] = "accept"
			}
			if f.Method == "item/permissions/requestApproval" {
				result = object{"permissions": object{}, "scope": "turn"}
				if allow {
					result["permissions"] = p.Permissions
				}
			}
			if rpc.in.Encode(object{"id": f.ID, "result": result}) != nil {
				return errNative
			}
			continue
		}
		if p.ThreadID != start.Thread.ID {
			continue
		}
		switch f.Method {
		case "item/started", "item/completed":
			item := p.Item
			kind, _ := item["type"].(string)
			switch kind {
			case "fileChange":
				id, _ := item["id"].(string)
				changes, _ := item["changes"].([]any)
				for _, v := range changes {
					ch, _ := v.(object)
					if path, ok := ch["path"].(string); ok {
						files[id] = append(files[id], path)
					}
				}
				item["type"] = "file_change"
			case "commandExecution":
				item["type"] = "command_execution"
				item["exit_code"] = item["exitCode"]
				item["aggregated_output"] = item["aggregatedOutput"]
			case "agentMessage":
				item["type"] = "agent_message"
			default:
				continue
			}
			if events.Encode(object{"type": strings.Replace(f.Method, "/", ".", 1), "item": item}) != nil {
				return errNative
			}
		case "thread/tokenUsage/updated":
			u := p.TokenUsage.Last
			usage = object{"input_tokens": u.InputTokens, "cached_input_tokens": u.CachedInputTokens, "output_tokens": u.OutputTokens}
		case "turn/completed":
			if p.Turn.ID != active.Turn.ID || p.Turn.Status != "completed" {
				return errNative
			}
			return events.Encode(object{"type": "turn.completed", "usage": usage})
		}
	}
	return errNative
}
