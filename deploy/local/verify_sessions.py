#!/usr/bin/env python3
"""Ordinary chat checks using a dedicated stack with chat-cli-fixture.cjs.
The fixture must be selected as the platform chat engine before running.
SKIFF_LOCAL_CONFIG_DIR may identify the running stack's deployment directory.
Optional trailing arguments run a browser command after the API checks.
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
def check_sessions():
    suffix = secrets.token_hex(5)
    owner = login(f"chat-owner-{suffix}@skiff.test")
    other = login(f"chat-other-{suffix}@skiff.test")
    base = "/api/v1"
    project = owner.request(base+"/projects","POST",{"name":"Chat fixture","description":"Verify ordinary chat session behavior"},201)["id"]
    bot = owner.request(base + "/bots", "POST", {"name": "Ordinary Chat Fixture", "project_id":project}, 201)["id"]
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
        assert not read["needs_you"] and not read["has_unread"] and read["unread_count"] == 0 and read["last_read_at"]
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(chat, a, "普通聊天第一条")
            wait_running(a)
            assert not session(a)["needs_you"]
            accepted = chat(a, "busy", 202)
            assert accepted["queued"] and accepted["message"]["status"] == "queued"
            owner.request(sp(a) + "/queue/" + accepted["message_id"], "DELETE", expected=204)
            reply = task.result()
        assert reply["session_id"] == a and "普通聊天第一条" in reply["text"]
        result = session(a)
        assert result["status"] == "idle" and result["unread_count"] == 1 and result["has_unread"]
        assert result["last_message_preview"].startswith("普通聊天测试回复")
        assert list_sessions()[0]["id"] == a
        history = owner.request(sp(a) + "/messages")["items"]
        assert [x["role"] for x in history] == ["user", "assistant"] and history[0]["content"] == "普通聊天第一条"
        assert owner.request(sp(b) + "/messages")["items"] == []
        # Only stopping the observed turn fences an in-flight reply.
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            task = pool.submit(chat, b, "reset old reply", 409)
            wait_running(b)
            turn = session(b)["active_turn_id"]
            state = owner.request(sp(b) + "/state", "PATCH", {"status": "idle", "needs_you": False, "has_unread": False})
            assert state["active_turn_id"] == turn and state["status"] == "running"
            stopped = owner.request(sp(b) + "/stop", "POST", {"turn_id": turn})
            assert stopped["stopped_turn_id"] == turn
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
        # A deterministic CLI failure must return idle, retaining the user message.
        failed = owner.request(bot2_path + "/sessions", "POST", {}, 201)["id"]
        owner.request(bot2_path + "/chat", "POST", {"session_id": failed, "message": "test model failure"}, 503)
        assert owner.request(bot2_path + "/sessions")["items"][0]["status"] == "idle"
        assert len(owner.request(sp(failed) + "/messages")["items"]) == 1
        owner.request(sp(failed), "DELETE", expected=204)
        owner.request(sp(b), "DELETE", expected=204)
        print("PASS: authenticated session CRUD, owner boundaries, ordinary text reply, unread/read/needs-you, queue admission, error/stop/delete fencing", flush=True)
        # Exercise the runtime's admission too: the incoming prompt fits,
        # but materializing the model/Skill/system files for a new CLI session does not.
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
    if not browser_only:
        check_sessions()
    if args:
        subprocess.run(args, check=True)
