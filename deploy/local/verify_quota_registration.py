#!/usr/bin/env python3
"""Check administrator-only registration and byte-exact cloud quota admission.

Run against an isolated local Compose stack. The quota override applies only
to the freshly created test user; it never changes any existing user's quota.
"""
import hashlib
import json
import os
import secrets
import subprocess
import time
from login import API, MAIL, Client, begin_login, login
from register_user import register

PROJECT = os.getenv("SKIFF_COMPOSE_PROJECT", "skiff-local")

def set_user_quota(user, n):
    # Only a newly created test user is modified, through local PostgreSQL.
    assert len(user)==32 and all(c in "0123456789abcdef" for c in user)
    subprocess.run(["docker","exec",PROJECT+"-postgres-1","psql","-U","bootstrap","-d","skiff","-v","ON_ERROR_STOP=1","-c",
        f"UPDATE users SET cloud_storage_quota_bytes={int(n)} WHERE id='{user}'"],check=True,stdout=subprocess.DEVNULL)

def check_registration():
    email = "quota-unknown-"+secrets.token_hex(6)+"@skiff.test"
    client = Client()
    challenge, _, _ = begin_login(client)
    before = {msg["ID"] for msg in client.request(MAIL+"/api/v1/messages")["messages"] or []}
    payload = {"identifier":email,"login_challenge":challenge}
    client.request("/login/codes","POST",payload,headers={"Origin":API})
    time.sleep(1)
    for msg in client.request(MAIL+"/api/v1/messages")["messages"] or []:
        assert msg["ID"] in before or not any(x.get("Address","").lower()==email for x in msg.get("To",[])), "unknown account received a code"
    rejected=client.request("/login","POST",{**payload,"verification_code":"000000"},expected=(400,401,403),headers={"Origin":API})
    assert rejected.get("error") and "response_parameters" not in rejected
    assert register(email), "unknown login unexpectedly created a user"
    assert not register(email), "registration must be idempotent"
    # Use a second provisioned address for immediate login without waiting
    # on the first address's normal resend cooldown.
    registered="quota-owner-"+secrets.token_hex(6)+"@skiff.test"
    assert register(registered)
    owner=login(registered)
    assert owner.request("/api/me")["user_id"]
    print("PASS unknown email receives no code, cannot log in, is not created; administrator registers idempotently and registered user logs in",flush=True)
    return owner

def check_storage(storage, node):
    assert storage == {
        "used_bytes": node["storage_used_bytes"], "quota_bytes": node["storage_quota_bytes"],
        "bot_used_bytes": node["bot_used_bytes"], "worker_used_bytes": node["worker_used_bytes"],
        "free_bytes": node["free_bytes"],
    }
    assert storage["used_bytes"] == storage["bot_used_bytes"] + storage["worker_used_bytes"]
    assert storage["free_bytes"] == max(0, storage["quota_bytes"] - storage["used_bytes"])

def quota_test(owner):
    me=owner.request("/api/me")
    user=me["user_id"]
    base="/api/v1"
    default_quota=me["cloud_storage"]["quota_bytes"]
    assert default_quota>0
    cloud=next(n for n in owner.request(base+"/nodes") if n["node_id"]=="cloud")
    assert cloud["storage_quota_bytes"]==default_quota
    def usage():
        storage=owner.request("/api/me")["cloud_storage"]
        node=next(n for n in owner.request(base+"/workspace")["nodes"] if n["node_id"]=="cloud")
        check_storage(storage, node)
        return storage["used_bytes"]
    def set_quota(n):
        set_user_quota(user,n)
    def refused(response):
        assert response["code"]=="CLOUD_STORAGE_QUOTA_EXCEEDED" and response["quota_bytes"]>=0 and response["used_bytes"]>=0,response
    initial=usage()
    project=owner.request(base+"/projects","POST",{"name":"Quota fixture","description":"Verify cloud workspace bytes"},201)
    bot=project["bot_ids"][0]
    bp=base+"/bots/"+bot
    project_bytes=usage()
    assert project_bytes>initial
    set_quota(project_bytes)
    refused(owner.request(bp+"/memory","POST",{"content":"quota"},413))
    memory=owner.request(bp+"/memory")
    refused(owner.request(bp+"/memory","PUT",{"content":"quota","content_hash":memory["content_hash"],"confirm":True},413))
    refused(owner.request(bp+"/chat","POST",{"message":"quota"},413))
    refused(owner.request(bp+"/workers","POST",{"task":"quota","node_id":"cloud","engine":"codex"},413))
    refused(owner.request(base+"/skills","POST",{"name":"Quota","content":"quota"},413))
    refused(owner.request(base+"/projects","POST",{"name":"Overflow","description":"This project cannot fit"},413))
    assert usage()==project_bytes
    owner.request(base+"/projects/"+project["id"],"DELETE",expected=204)
    assert usage()==initial
    set_quota(default_quota)
    print("PASS configured default, workspace bytes, exact admission, memory/chat/Worker/Skill/project rejection, cleanup releases bytes",flush=True)

if __name__=="__main__":
    quota_test(check_registration())
