#!/usr/bin/env python3
"""Real local Identity/Gateway/Postgres end-to-end acceptance for the personal workspace.
The device executes only a deterministic fixture in a fresh, private worker directory.
"""
import json
import os
from pathlib import Path
import secrets
import shutil
import subprocess
import tempfile
import urllib.request
import sys

# Offline contract check must not load login.py (which reads the local .env).
if __name__ == "__main__" and sys.argv[1:] == ["--event-contract"]:
    from workspace.api.check_contract import check as check_events
    check_events()
    raise SystemExit(0)

from login import API, Client, login_registered as login
from shared.host_fixture import ROOT, device_fixture, eventually

BASE = "/api/v1"

def check(message):
    print("PASS:", message, flush=True)

def main():
    anonymous = Client()
    assert 'id="root"' in anonymous.request("/")
    missing = anonymous.request("/nonexistent", expected=404)
    assert missing == (ROOT / "apps/web/public/404.html").read_text()
    for path in ("/operations", "/operations/", "/operations/nested", "/skiff/operations",
                 "/skiff/operations/", "/_internal/ops-auth", "/internal/admin-session"):
        page = anonymous.request(path, expected=404)
        assert page == missing
    assert isinstance(anonymous.request("/identity-api/internal/admin-session", expected=404), dict)
    check("root workspace, hidden operations and private Identity probe")
    assert anonymous.request("/api/capabilities")["auto_registration_enabled"] is False
    anonymous.request("/api/me", expected=401)
    suffix = secrets.token_hex(5)
    owner = login("anchor-owner-" + suffix + "@skiff.test")
    other = login("anchor-other-" + suffix + "@skiff.test")
    assert owner.request(BASE+"/workspace")["onboarding"]["stage"] == "host_required"
    assert not other.request(BASE+"/workspace")["bots"]
    with device_fixture(owner) as node:
        verify(owner, other, node)


def verify(owner, other, node):
    request = lambda path, *args, **kw: owner.request(BASE + path, *args, **kw)
    me = owner.request("/api/me")
    assert me == owner.request("/api/me") and me["user_id"] != other.request("/api/me")["user_id"]
    created = request("/bots/first", "POST", {"name":"Ella","host_node_id":node}, 200)
    assert created["replayed"]
    bots = request("/bots")
    assert len(bots) == 1 and bots[0]["kind"] == "secretary"
    secretary = bots[0]["id"]
    snapshot=request("/workspace")
    assert set(snapshot)>={"bots","skills","nodes","workers","sessions","tasks"}
    assert "connectors" not in snapshot and "connectors" in snapshot["bots"][0]
    assert snapshot["bots"][0]["id"] == secretary and "memory" not in snapshot["bots"][0] and snapshot["bots"][0]["skill_ids"]
    assert snapshot["onboarding"]["stage"] == "complete" and created["bot"]["id"] == secretary
    assert not other.request(BASE+"/workspace")["bots"]
    assert snapshot["tasks"] == [] and not {"projects","groups"}.intersection(snapshot)
    welcome, = snapshot["sessions"]
    assert welcome["bot_id"] == secretary and welcome["title"] in {"欢迎使用派派协作", "Welcome to PaiCo"}
    assert welcome["status"] == "idle" and welcome["active_turn_id"] is None and welcome["unread_count"] == 1
    greeting, = request("/sessions/" + welcome["id"] + "/messages")["items"]
    assert greeting["role"] == "assistant" and greeting["turn_id"] is None
    assert "Ella" in greeting["content"]
    check("explicit first Pai creates one prewritten Ella welcome and no model turn")
    pool=request("/bot-avatars")
    assert len(pool)==27 and len({a["file_id"] for a in pool})==27
    ella = next(a for a in pool if a["id"] == "mascot:ella")
    assert ella["exclusive_to"] == "ella" and all(a["protected"] and (a == ella or "exclusive_to" not in a) for a in pool)
    avatar=bots[0]
    assert avatar["avatar"]=="mascot:ella" and avatar["avatar_file_id"]==ella["file_id"] and avatar["avatar_filename"]==ella["filename"]
    grant=request("/bot-avatar-files/"+avatar["avatar_file_id"]+"/download","POST",{})
    assert set(grant)=={"url","expires_at","filename"} and grant["filename"]==avatar["avatar_filename"]
    with urllib.request.urlopen(API+grant["url"]) as response:
        assert response.status==200 and response.headers["Content-Type"]=="image/png" and response.read()[:8]==b"\x89PNG\r\n\x1a\n"
    request("/bot-avatar-files/"+avatar["avatar_file_id"],"DELETE",expected=(403,404,405))
    request("/bots/"+secretary,"PATCH",{"avatar":"mascot:design"})
    changed_avatar=request("/bots/"+secretary)
    assert changed_avatar["avatar_filename"]!=avatar["avatar_filename"] and changed_avatar["avatar_file_id"]!=avatar["avatar_file_id"]
    request("/bots/"+secretary,"PATCH",{"avatar":"mascot:ella"})
    check("27 selectable static Pai avatars (26 ordinary and Ella exclusive), logical file references, short-lived PNG download, protected deletion and avatar updates")
    assert {skill["name"] for skill in request("/bots/" + secretary + "/skills")} == {"device-onboarding"}
    request("/bots/" + secretary, "DELETE", expected=409)
    member = request("/bots", "POST", {"host_node_id":node,"name": "独立开发派派", "description": "开发和文档"}, 201)
    peer = request("/bots", "POST", {"host_node_id":node,"name": "独立测试派派", "description": "测试与验收"}, 201)
    request("/tasks", "POST", {"description": "a"}, 400)
    assert member["kind"] == peer["kind"] == "member"
    check("OIDC user isolation, protected secretary, independent members")

    assert len(request("/bots")) == 3
    body = {"title": "复核 🌿 Release", "description": "交付清单", "client_request_id": secrets.token_hex(12)}
    task = request("/tasks", "POST", body, 201)
    assert not task["bot_id"] and not task["session_id"]
    assert request("/tasks", "POST", body, 201) == task
    request("/tasks", "POST", {**body, "title":"changed"}, 409)
    path = "/tasks/" + task["id"]
    version = {"expected_version": task["version"]}
    started = request(path + "/start", "POST", version)
    request(path, "PATCH", {**version, "title":"stale"}, 409)
    closed = request(path, "PATCH", {"status":"done", "expected_version":started["version"]})
    assert not request("/tasks?task_id=" + task["id"])["tasks"]
    search = "/search?scope=tasks&q=" + task["code"].lower()
    hit, = request(search)["tasks"]
    assert hit["id"] == task["id"] and hit["status"] == "done"
    assert not other.request(BASE+search)["tasks"]
    assert not other.request(BASE+"/tasks?status=all&task_id="+task["id"])["tasks"]
    opened = request(path + "/reopen", "POST", {"expected_version":closed["version"]})
    assert opened["code"] == task["code"] and opened["epoch"] == closed["epoch"] + 1
    request(path, "PATCH", {"status":"canceled", "expected_version":opened["version"]})
    request("/bots/"+member["id"]+"/memory",expected=404)
    other.request(BASE+"/bots/"+member["id"]+"/memory",expected=404)
    lookup = request("/bots/"+member["id"]+"/collaborators")
    assert lookup["resolved_scope"] == "global" and peer["id"] in {b["bot_id"] for b in lookup["items"]}
    check("permanent codes, retry, stale edit, history, reopen and account isolation")

    member_api = "/bots/" + member["id"]
    sid = request(member_api + "/sessions", "POST", {"title": "本机验收"}, 201)["id"]
    with tempfile.TemporaryDirectory(prefix="skiff-audit-fixture-") as tmp:
        tmp = Path(tmp).resolve()
        toolbox = tmp / "state/cli-toolbox/codex"
        fixture = toolbox / "v-1/bin/codex"
        fixture.parent.mkdir(parents=True)
        (toolbox / "current").write_text("v-1\n")
        fixture.write_bytes((ROOT / "tests/fixtures/chat/chat-cli-fixture.cjs").read_bytes())
        fixture.chmod(0o700)
        (tmp/".codex").mkdir()
        (tmp/".codex"/"auth.json").write_text('{"fixture":true}')
        (tmp/".codex"/"config.toml").write_text('model = "fixture-model"\n')
        runner=tmp/"runner"
        subprocess.run(["go","build","-o",str(runner),"./node-runner"],cwd=ROOT,check=True)
        cfg=tmp/"node.json"
        cfg.write_text(json.dumps({"server":API,"user_id":me["user_id"],"node_id":"audit-pc","name":"Audit fixture",
                                   "device_type":"desktop","state_dir":str(tmp/"state"),"host_node":shutil.which("node"),
                                   "host_module":str(ROOT/"runtime/bot-runtime/host.mjs")}))
        process=subprocess.Popen([str(runner),"-config",str(cfg)],env={"HOME":str(tmp),"PATH":os.environ["PATH"],"SKIFF_TOKEN":owner.token},stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        try:
            eventually(lambda: any(n["node_id"]=="audit-pc" and n["online"] for n in request("/nodes")))
            agents = "/nodes/audit-pc/agents"
            codex = eventually(lambda: next((a for a in request(agents) if a["engine"] == "codex" and a["ready"]), None))
            request(agents + "/" + codex["id"], "PATCH", {"enabled":False})
            route_path = member_api + "/execution-route?node_id=audit-pc"
            assert request(route_path)["status"] == "agent_unavailable"
            enabled = request(agents, "POST", {"engine":"codex", "enabled":True}, 200)
            assert enabled["id"] == codex["id"]
            request("/nodes/audit-pc", "PATCH", {"default_worker_engine": "codex"})
            route = request(route_path)
            assert route["status"] == "ready" and route["engine"] == "codex"
            result = request(member_api + "/workers", "POST", {"task":"验证独立工作目录", "node_id":"audit-pc"}, 202)
            job=eventually(lambda: (lambda w:w if w["status"] in ("succeeded","failed") else None)(request("/workers/"+result["worker_id"])))
            assert job["status"] == "succeeded" and job["node_id"] == "audit-pc" and job["engine"] == "codex"
            eventually(lambda: request("/bots/"+member["id"])["last_node_id"]=="audit-pc")
            request("/nodes/audit-pc","DELETE",expected=204)
            assert request("/bots/"+member["id"])["last_node_id"] is None
            check("real fixture routing and dispatch, device default, terminal result, deleted preference")
        finally:
            process.terminate()
            process.wait(timeout=10)

    task = request("/tasks", "POST", {"title": "确认验收", "status": "doing"}, 201)
    connectors = "/bots/" + member["id"] + "/connectors"
    request(connectors, "POST", {"name": "Unconfigured", "enabled": True}, 400)
    connector = request(connectors, "POST", {"name": "Unconfigured", "enabled": False}, 201)
    path = connectors + "/" + connector["id"]
    assert request(path + "/status")["status"] == "disabled"
    request(path, "DELETE", expected=204)
    assert request("/tasks/" + task["id"], "PATCH", {"status": "canceled", "expected_version": task["version"]})["status"] == "canceled"
    assert request(member_api)["id"] == member["id"]
    request("/sessions/"+sid+"/messages")
    retained, = request("/tasks?status=canceled&task_id=" + task["id"])["tasks"]
    assert retained["status"] == "canceled" and not retained["bot_id"] and not retained["session_id"] and retained["code"] == task["code"]
    request(member_api, "DELETE", expected=409)  # The worker did not close its parent task.
    parent, = request("/tasks?task_id=" + result["task_id"])["tasks"]
    request("/tasks/" + result["task_id"], "PATCH", {"status": "done", "expected_version":parent["version"]})
    request(member_api, "DELETE", expected=204)
    request("/sessions/"+sid+"/messages",expected=404)
    check("task cancellation retains independent members and sessions; member deletion removes its sessions")
    print("All personal workspace gateway checks passed.",flush=True)

if __name__=="__main__":
    main()
