#!/usr/bin/env python3
"""Real local Identity/Gateway/Postgres end-to-end acceptance for the personal workspace.
The device executes only a deterministic fixture in a temporary approved repository.
"""
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile
import time
import urllib.request
import sys

# Offline contract check must not load login.py (which reads the local .env).
if __name__ == "__main__" and sys.argv[1:] == ["--event-contract"]:
    sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
    from events.check_contract import check as check_events
    check_events()
    raise SystemExit(0)

from login import API, Client, HERE, login_registered as login

ROOT = HERE.parent.parent
BASE = "/api/v1"

def check(message):
    print("PASS:", message, flush=True)

def eventually(fn, timeout=45):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = fn()
        if value:
            return value
        time.sleep(.2)
    raise AssertionError("timed out")

def main():
    Client().request("/api/me", expected=401)
    suffix = secrets.token_hex(5)
    owner = login("anchor-owner-" + suffix + "@skiff.test")
    other = login("anchor-other-" + suffix + "@skiff.test")
    request = lambda path, *args, **kw: owner.request(BASE + path, *args, **kw)
    me = owner.request("/api/me")
    assert me == owner.request("/api/me") and me["user_id"] != other.request("/api/me")["user_id"]
    bots = request("/bots")
    assert len(bots) == 1 and bots[0]["kind"] == "secretary" and bots[0]["project_id"] is None
    secretary = bots[0]["id"]
    snapshot=request("/workspace")
    assert set(snapshot)>={"bots","projects","groups","skills","nodes","items","workers","sessions","connectors"}
    assert snapshot["bots"][0]["id"] == secretary and "memory" in snapshot["bots"][0] and snapshot["bots"][0]["skill_ids"]
    assert other.request(BASE+"/workspace")["bots"][0]["id"] != secretary
    assert snapshot["projects"] == [] and snapshot["groups"] == [] and snapshot["sessions"] == []
    pool=request("/bot-avatars")
    assert len(pool)==25 and len({a["file_id"] for a in pool})==25
    ella = next(a for a in pool if a["id"] == "mascot:ella")
    assert ella["exclusive_to"] == "ella" and all(a["protected"] and (a == ella or "exclusive_to" not in a) for a in pool)
    avatar=bots[0]
    assert avatar["avatar"]=="mascot:ella" and avatar["avatar_file_id"]==ella["file_id"] and avatar["avatar_filename"]==ella["filename"]
    grant=request("/bot-avatar-files/"+avatar["avatar_file_id"]+"/download","POST",{})
    assert set(grant)=={"url","expires_at","filename"} and grant["filename"]==avatar["avatar_filename"]
    with urllib.request.urlopen(API+grant["url"]) as response:
        assert response.status==200 and response.headers["Content-Type"]=="image/png" and response.read()[:8]==b"\x89PNG\r\n\x1a\n"
    request("/bot-avatar-files/"+avatar["avatar_file_id"],"DELETE",expected=(403,405))
    request("/bots/"+secretary,"PATCH",{"avatar":"mascot:scallop"})
    changed_avatar=request("/bots/"+secretary)
    assert changed_avatar["avatar_filename"]!=avatar["avatar_filename"] and changed_avatar["avatar_file_id"]!=avatar["avatar_file_id"]
    request("/bots/"+secretary,"PATCH",{"avatar":"mascot:ella"})
    check("25 retained flat Pai avatars (24 ordinary and Ella exclusive), logical file references, short-lived PNG download, protected deletion and avatar updates")
    cloud = request("/nodes")[0]
    assert cloud["kind"] == "cloud" and cloud["online"] and set(cloud["engines"]) <= {"codex","claude","agy","zcode","gemini"}
    assert request("/bots/" + secretary + "/skills")[0]["name"] == "project-bootstrap"
    request("/bots/" + secretary, "DELETE", expected=409)
    member = request("/bots", "POST", {"name": "独立开发派派", "description": "开发和文档"}, 201)
    peer = request("/bots", "POST", {"name": "独立测试派派", "description": "测试与验收"}, 201)
    request("/projects", "POST", {"description": "a"}, 400)
    check("OIDC user isolation, protected secretary, independent members")

    def chat(message, session=None, bot=secretary, **extra):
        return request("/bots/" + bot + "/chat", "POST", {"message":message, **({"session_id":session} if session else {}), **extra})
    p1 = request("/projects", "POST", {"name":"独立项目 A","member_relations":[{"bot_id":member["id"],"relation_description":"研发"}]}, 201)
    p2 = request("/projects", "POST", {"name":"独立项目 B","bot_ids":[peer["id"]]},201)
    assert p1["node_ids"] == [] and p1["bot_ids"] == [member["id"]]
    assert len(request("/bots")) == 3
    changed = request("/projects/"+p1["id"],"PATCH",{"name":"项目 A 改名","context_note":"# 共享信息"})
    assert changed["code"] == p1["code"] and changed["context_note"] == "# 共享信息"
    request("/projects/"+p1["id"]+"/nodes","POST",{"node_id":"cloud"},410)
    request("/projects/"+p1["id"]+"/nodes/cloud","DELETE",expected=410)
    other.request(BASE+"/projects/"+p1["id"],expected=404)
    other.request(BASE+"/bots/"+member["id"]+"/memory",expected=404)
    g = request("/project-groups", "POST", {"name":"测试项目组","project_ids":[p1["id"],p2["id"]]},201)
    assert set(g["project_ids"]) == {p1["id"], p2["id"]}
    lookup = request("/bots/"+member["id"]+"/collaborators")
    assert lookup["resolved_scope"] == "project_group" and peer["id"] in {b["bot_id"] for b in lookup["items"]}
    request("/project-groups/"+g["id"],"DELETE",expected=204)
    assert request("/projects/"+p1["id"])["group_id"] is None
    check("independent projects, immutable codes, group lookup, obsolete node binding 410")

    with tempfile.TemporaryDirectory(prefix="skiff-audit-fixture-") as tmp:
        tmp = Path(tmp).resolve()
        repo=tmp/"repo"; repo.mkdir()
        subprocess.run(["git","-C",str(repo),"init","-q"],check=True)
        (repo/"README.md").write_text("safe test fixture\n")
        subprocess.run(["git","-C",str(repo),"add","."],check=True)
        subprocess.run(["git","-C",str(repo),"-c","user.email=fixture@skiff.test","-c","user.name=Fixture","commit","-qm","fixture"],check=True)
        fixture=tmp/"codex"
        fixture.write_bytes(Path(__file__).with_name("chat-cli-fixture.cjs").read_bytes())
        fixture.chmod(0o700)
        (tmp/".codex").mkdir()
        (tmp/".codex"/"auth.json").write_text('{"fixture":true}')
        (tmp/".codex"/"config.toml").write_text('model = "fixture-model"\n')
        runner=tmp/"runner"
        subprocess.run(["go","build","-o",str(runner),"./node-runner"],cwd=ROOT,check=True)
        cfg=tmp/"node.json"
        cfg.write_text(json.dumps({"server":API,"user_id":me["user_id"],"node_id":"audit-pc","name":"Audit fixture","state_dir":str(tmp/"state"),"allowed_repos":[str(repo)],"engines":{"codex":{"executable":str(fixture)}}}))
        process=subprocess.Popen([str(runner),"-config",str(cfg)],env={"HOME":str(tmp),"PATH":os.environ["PATH"],"SKIFF_TOKEN":owner.token},stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
        try:
            eventually(lambda: any(n["node_id"]=="audit-pc" and n["online"] for n in request("/nodes")))
            assert request("/nodes/audit-pc/agents") == []
            route=chat("执行任务：验证临时仓库中的文档",bot=member["id"],execute=True,node_id="audit-pc")
            assert route["execution_route"]["status"]=="agent_unavailable"
            assert any(o["id"]=="cloud" for o in route["execution_route"]["options"])
            agent=request("/nodes/audit-pc/agents","POST",{"name":"Codex fixture","engine":"codex"},201)
            request("/nodes/audit-pc","PATCH",{"default_worker_engine":"codex"})
            result=request("/sessions/"+route["session_id"]+"/execution","POST",{"confirm":True,"node_id":"audit-pc"},202)
            job=eventually(lambda: (lambda w:w if w["status"] in ("succeeded","failed") else None)(request("/workers/"+result["worker_id"])))
            assert job["status"]=="succeeded",job
            sid=route["session_id"]
            assert job["session_id"]==sid and job["message_id"]
            history=request("/sessions/"+sid+"/messages")["items"]
            assert any(w["id"]==job["id"] and w["status"]=="succeeded" for m in history for w in m.get("workers",[]))
            eventually(lambda: request("/bots/"+member["id"])["last_node_id"]=="audit-pc")
            request("/nodes/audit-pc","DELETE",expected=204)
            assert request("/bots/"+member["id"])["last_node_id"] is None
            check("real fixture dispatch, device default, original session card, terminal result, deleted preference")
        finally:
            process.terminate()
            process.wait(timeout=10)

    item=request("/items","POST",{"project_id":p1["id"],"title":"确认验收","status":"needs-you"},201)
    connector=request("/connectors","POST",{"name":"Unconfigured","enabled":True},201)
    assert request("/connectors/"+connector["id"]+"/status")["status"]=="unconfigured"
    request("/connectors/"+connector["id"],"DELETE",expected=204)
    request("/projects/"+p1["id"],"DELETE",expected=204)
    assert request("/bots/"+member["id"])["id"]==member["id"]
    request("/sessions/"+sid+"/messages")
    request("/items/"+item["id"],expected=404)
    request("/bots/"+member["id"],"DELETE",expected=204)
    request("/sessions/"+sid+"/messages",expected=404)
    check("project deletion retains independent members and sessions; member deletion removes its sessions")
    print("All personal workspace gateway checks passed.",flush=True)

if __name__=="__main__":
    main()
