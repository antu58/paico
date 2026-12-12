#!/usr/bin/env python3
"""Ordinary chat integration checks using real local Gateway, DB and Pi RPC.
Only a deterministic plain-text model transport is substituted; no task tools
or execution processes are invoked. Run against the dedicated local stack only.
SKIFF_LOCAL_CONFIG_DIR may identify the running stack's deployment directory.
Optional trailing arguments run a browser command while the test provider is live.
Use --browser-only before that command to avoid repeating API checks.
"""
import concurrent.futures
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import time

CONFIG = Path(os.environ.get("SKIFF_LOCAL_CONFIG_DIR", Path(__file__).resolve().parent))
sys.path.insert(0, str(CONFIG))
from login import login_registered as login, Client  # noqa: E402
from verify_quota_registration import set_user_quota
from model_fixture import managed_model

COMPOSE = ["docker", "compose", "-p", os.getenv("SKIFF_COMPOSE_PROJECT", "skiff-local"), "-f", str(CONFIG / "docker-compose.yml"), "--env-file", str(CONFIG / ".env")]
MODEL = "skiff-chat-fixture/chat-test"
FIXTURE = '''
import http from "node:http";
const server = http.createServer(async (req,res) => {
  if (req.method !== "POST" || req.url !== "/v1/chat/completions") { res.writeHead(404).end(); return; }
  const chunks=[];
  for await (const chunk of req) chunks.push(chunk);
  const body=JSON.parse(Buffer.concat(chunks));
  const last=[...body.messages].reverse().find(m=>m.role==="user");
  const prompt=typeof last.content==="string"?last.content:last.content.map(x=>x.text||"").join("");
  if(prompt==="test model failure") { res.writeHead(400,{"Content-Type":"application/json"}); res.end(JSON.stringify({error:{message:"fixture failure",type:"invalid_request_error"}})); return; }
  await new Promise(resolve=>setTimeout(resolve,1300));
  const chunk=(delta,finish_reason=null)=>({id:"chat-session-fixture",object:"chat.completion.chunk",created:Math.floor(Date.now()/1000),model:body.model,choices:[{index:0,delta,finish_reason}]});
  res.writeHead(200,{"Content-Type":"text/event-stream","Cache-Control":"no-cache"});
  for(const value of [chunk({role:"assistant"}),chunk({content:"普通聊天测试回复："+prompt}),chunk({},"stop")])res.write("data: "+JSON.stringify(value)+"\\n\\n");
  res.end("data: [DONE]\\n\\n");
});
server.listen(19893,"127.0.0.1",()=>console.log("READY "+process.pid));
'''


def provider():
    return managed_model(COMPOSE, "skiff-chat-fixture", "chat-test", 19893, FIXTURE)


def check_sessions():
    suffix = secrets.token_hex(5)
    owner = login(f"chat-owner-{suffix}@skiff.test")
    other = login(f"chat-other-{suffix}@skiff.test")
    base = "/api/v1"
    project = owner.request(base+"/projects","POST",{"name":"Chat fixture","description":"Verify ordinary chat session behavior"},201)["id"]
    bot = owner.request(base + "/bots", "POST", {"name": "Ordinary Chat Fixture", "project_id":project,"model": MODEL, "thinking": "off"}, 201)["id"]
    bot2 = owner.request(base + "/bots", "POST", {"name": "Other Pai","project_id":project}, 201)["id"]
    bot_path = f"/api/v1/bots/{bot}"
    bot2_path = f"/api/v1/bots/{bot2}"
    sessions = bot_path + "/sessions"
    sp = lambda sid: f"/api/v1/sessions/{sid}"
    def list_sessions():
        return owner.request(sessions)["items"]
    def session(sid):
        return next(x for x in list_sessions() if x["id"] == sid)
    def wait_running(sid):
        for _ in range(80):
            if session(sid)["status"] == "running": return
            time.sleep(.05)
        raise AssertionError("ordinary HTTP chat never became running")
    def chat(sid, message, expected=200):
        return Client(owner.token).request(bot_path + "/chat", "POST", {"session_id": sid, "message": message}, expected)
    try:
        assert list_sessions() == []
        first = owner.request(sessions, "POST", {}, 201)
        a = first["id"]
        b = owner.request(sessions, "POST", {"title": "Other ordinary chat"}, 201)["id"]
        assert first["status"] == "idle" and not first["has_unread"] and not first["needs_you"] and first["unread_count"] == 0
        assert [x["id"] for x in list_sessions()] == [b, a]
        assert owner.request(sp(a) + "/messages")["items"] == []
        other.request(sp(a) + "/messages", expected=404)
        other.request(sp(a) + "/state", "PATCH", {"needs_you": True}, 404)
        other.request(sp(a), "DELETE", expected=404)
        owner.request(bot2_path + "/chat", "POST", {"session_id": a, "message": "wrong bot"}, 404)
        owner.request(sp(a) + "/state", "PATCH", {"needs_you": True, "has_unread": True})
        read = owner.request(sp(a) + "/read", "POST")
        assert read["needs_you"] and not read["has_unread"] and read["unread_count"] == 0 and read["last_read_at"]
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(chat, a, "普通聊天第一条")
            wait_running(a)
            assert session(a)["needs_you"]
            chat(a, "busy", 409)
            reply = task.result()
        assert reply["session_id"] == a and "普通聊天第一条" in reply["text"]
        result = session(a)
        assert result["status"] == "idle" and result["unread_count"] == 1 and result["has_unread"]
        assert result["last_message_preview"].startswith("普通聊天测试回复")
        assert list_sessions()[0]["id"] == a
        history = owner.request(sp(a) + "/messages")["items"]
        assert [x["role"] for x in history] == ["user", "assistant"] and history[0]["content"] == "普通聊天第一条"
        assert owner.request(sp(b) + "/messages")["items"] == []
        # Reset fences a reply already in flight, without deleting the user message.
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(chat, b, "reset old reply", 409)
            wait_running(b)
            owner.request(sp(b) + "/state", "PATCH", {"status": "idle", "needs_you": False, "has_unread": False})
            task.result()
        assert session(b)["status"] == "idle" and len(owner.request(sp(b) + "/messages")["items"]) == 1
        # Deletion is final even while an ordinary reply is being returned.
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(chat, a, "delete old reply", 409)
            wait_running(a)
            owner.request(sp(a), "DELETE", expected=204)
            task.result()
        owner.request(sp(a) + "/messages", expected=404)
        assert all(x["id"] != a for x in list_sessions())
        # A deterministic provider failure must return idle, retaining the user message.
        failed = owner.request(bot2_path + "/sessions", "POST", {}, 201)["id"]
        owner.request(bot2_path + "/chat", "POST", {"session_id": failed, "message": "test model failure"}, 503)
        assert owner.request(bot2_path + "/sessions")["items"][0]["status"] == "idle"
        assert len(owner.request(sp(failed) + "/messages")["items"]) == 1
        owner.request(sp(failed), "DELETE", expected=204)
        owner.request(sp(b), "DELETE", expected=204)
        print("PASS: authenticated session CRUD, owner boundaries, ordinary text reply, unread/read/needs-you, running conflict, error/reset/delete fencing", flush=True)
        # Exercise the runtime's admission too: the incoming prompt fits,
        # but materializing the model/Skill/system files for a new RPC does not.
        fresh=owner.request(sessions,"POST",{},201)["id"]
        me=owner.request("/api/me")
        uid=me["user_id"]
        initial=me["cloud_storage"]
        try:
            set_user_quota(uid,initial["used_bytes"]+128)
            error=chat(fresh,"fits prompt",413)
            assert error["code"]=="CLOUD_STORAGE_QUOTA_EXCEEDED",error
            assert owner.request("/api/me")["cloud_storage"]["used_bytes"]==initial["used_bytes"]
            set_user_quota(uid,initial["quota_bytes"])
            chat(fresh,"seed conversation")
            baseline=owner.request("/api/me")["cloud_storage"]["used_bytes"]
            # The message fits, but echoed model output and JSONL history
            # would surpass the quota. A rejected turn retains prior history.
            set_user_quota(uid,baseline+1150)
            error=chat(fresh,"x"*1024,413)
            assert error["code"]=="CLOUD_STORAGE_QUOTA_EXCEEDED",error
            assert owner.request("/api/me")["cloud_storage"]["used_bytes"]<=baseline
            print("PASS: runtime file admission and over-quota model session rollback",flush=True)
        finally:
            set_user_quota(uid,initial["quota_bytes"])
            owner.request(sp(fresh),"DELETE",expected=204)
    finally:
        owner.request(base + "/projects/" + project, "DELETE", expected=204)


if __name__ == "__main__":
    args = sys.argv[1:]
    browser_only = bool(args and args[0] == "--browser-only")
    if browser_only:
        args.pop(0)
        if not args:
            raise SystemExit("--browser-only requires a command")
    with provider():
        if not browser_only:
            check_sessions()
        if args:
            subprocess.run(args, check=True)
