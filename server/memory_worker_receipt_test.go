package main

import (
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

func memoryDeviceDispatcher(t *testing.T, f *collaborationFixture, mid string) func(string) string {
	t.Helper()
	a := f.a
	call := a.calls[f.sender]
	call.SourceMessageID = mid
	a.calls[f.sender] = call
	dispatch := runtimeDeviceDispatcher(t, f)
	return func(task string) string { return dispatch(f.sender, task) }
}

func runtimeDeviceSocket(t *testing.T, f *collaborationFixture) *websocket.Conn {
	t.Helper()
	a, ctx, user := f.a, f.ctx, f.p.UserID
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	connect, disconnect := reauditSocket(t, a, f.p, "codex")
	ws := connect("test-device")
	t.Cleanup(func() { disconnect(ws, "test-device") })
	exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'test-device',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", user, id())
	exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='test-device'", user)
	exec(ctx, a.db, "UPDATE agent_nodes SET alias='My laptop' WHERE user_id=$1 AND id='test-device'", user)
	return ws
}

func runtimeDeviceDispatcher(t *testing.T, f *collaborationFixture) func(string, string) string {
	t.Helper()
	ws := runtimeDeviceSocket(t, f)
	return func(token, task string) string {
		t.Helper()
		f.tool(token, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:My laptop", "description": task}}, 202)
		return readSharedDispatch(t, ws).Job.ID
	}
}

func TestActionBridgeDeviceTitle(t *testing.T) {
	f, _, mid := personalFixture(t)
	// Set up the normal online worker and owner provenance.
	memoryDeviceDispatcher(t, f, mid)
	const title = "创建 PaiCo 项目上手手册"
	goal := strings.Repeat("在工作区创建并核对手册。", 12)
	f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:My laptop", "title": title, "description": goal}}, 202)
	f.fact("SELECT FROM items i JOIN workers w ON w.task_id=i.id WHERE w.session_id=$1 AND i.title=$2 AND w.task_title=$2 AND w.task=$3", f.origin, title, goal)
}
