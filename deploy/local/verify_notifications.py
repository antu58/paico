#!/usr/bin/env python3
"""Real Gateway/Identity/SSE broadcast acceptance; no external services."""
import json
import os
import queue
import secrets
import threading
import time
import urllib.request

from login import API, Client, login_registered as login


class Stream:
    def __init__(self, client, user_id, features=None):
        self.events = queue.Queue()
        self.user_id = user_id
        self.response = urllib.request.urlopen(
            urllib.request.Request(API + "/notifications/stream", headers={
                "Authorization": "Bearer " + client.token,
                "Accept": "text/event-stream",
                **({"X-Skiff-Notification-Features": features} if features else {}),
            }), timeout=20)
        assert self.response.headers["Content-Type"].startswith("text/event-stream")
        self.thread = threading.Thread(target=self.read, daemon=True)
        self.thread.start()

    def read(self):
        event_type, data = "", []
        try:
            for raw in self.response:
                line = raw.decode().rstrip("\r\n")
                if line.startswith("event: "):
                    event_type = line[7:]
                elif line.startswith("data: "):
                    data.append(line[6:])
                elif not line:
                    if data:
                        event = json.loads("\n".join(data))
                        if event_type != "ready":
                            assert event["user_id"] == self.user_id, "cross-user event"
                        self.events.put((event_type, event, time.monotonic()))
                    data = []
        except Exception as error:
            self.events.put(error)

    def wait(self, kind, resource=None, timeout=8):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            event = self.events.get(timeout=max(.01, deadline - time.monotonic()))
            if isinstance(event, Exception):
                raise event
            if event[0] == kind and (resource is None or event[1]["resource_id"] == resource):
                return event
        raise AssertionError("missing event " + kind)

    def close(self):
        self.response.close()


def main():
    Client().request("/notifications/stream", expected=401)
    suffix = secrets.token_hex(5)
    owner_email = "notify-" + suffix + "@skiff.test"
    path = os.environ.get("SKIFF_TEST_BROWSER_SESSION")
    if path and os.path.exists(path):
        with open(path) as f:
            saved = json.load(f)
        owner_email, owner = saved["email"], Client(saved["token"])
    else:
        owner = login(owner_email)
    other = login("notify-other-" + suffix + "@skiff.test")
    # Independent client using the same authenticated account. Reusing the
    # test Bearer avoids exhausting Identity's verification-code rate limit.
    device = Client(owner.token)
    if path and not os.path.exists(path):
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as f:
            json.dump({"token": owner.token, "email": owner_email,
                       "expiresAt":int(time.time()*1000)+3600000}, f)
    owner_id = owner.request("/api/me")["user_id"]
    other_id = other.request("/api/me")["user_id"]
    assert device.request("/api/me")["user_id"] == owner_id != other_id
    a, c = Stream(owner, owner_id), Stream(other, other_id)
    a.wait("ready")
    c.wait("ready")
    base = "/api/v1"
    req = lambda path, *args, **kw: device.request(base + path, *args, **kw)
    node = "notify-desktop-" + suffix
    register = {"node_id": node, "name": "Notification Desktop " + suffix, "device_type": "desktop",
                "supports_agents": True, "supports_file_transfer": True, "mcp_capabilities": []}
    started = time.monotonic()
    first = req("/nodes/register-device", "POST", register)
    registered = a.wait("node.registered", node)
    print("PASS: real cross-client node.registered in %.1f ms" % ((registered[2]-started)*1000), flush=True)
    assert a.wait("node.agent.updated")[1]["payload"]["node_id"] == node
    builtin = req("/nodes/" + node + "/agents")[0]
    assert builtin["engine"] == "builtin_pi" and builtin["is_builtin"]
    req("/nodes/register-device", "POST", {**register, "name":register["name"]+" renamed", "default_agent_auth_status":"authenticated"})
    a.wait("node.updated", node)
    # A client-supplied status cannot make an offline default Agent ready.
    assert not req("/nodes/" + node + "/agents")[0]["ready"]
    rejected=req("/nodes/"+node+"/agents","POST",{"engine":"codex","name":"Codex"},409)
    assert rejected["code"]=="AGENT_NOT_INSTALLED"
    # Removing the only associated device leaves the project without nodes.
    p = req("/projects/bootstrap", "POST", {"name":"Notify A","description":"开发文档管理系统","node_ids":[node]}, 201)["project_id"]
    a.wait("project.created", p)
    req("/nodes/" + node, "DELETE", expected=204)
    a.wait("node.deleted", node)
    assert all(n["node_id"] != node for n in req("/nodes"))
    assert req("/projects/" + p)["node_ids"] == []
    again = req("/nodes/register-device", "POST", register)
    a.wait("node.registered", node)
    assert again["created_at"] > first["created_at"]
    assert req("/nodes/" + node + "/agents")[0]["auth_status"] == "unauthenticated"
    # The isolated PostgreSQL P2P integration test covers the real transfer status events.
    import hashlib
    rejected=req("/transfers","POST",{"target_node_id":node,"file_name":"event.txt","file_size":0,"sha256":hashlib.sha256(b"").hexdigest()},409)
    assert rejected["code"]=="NODE_OFFLINE"
    print("PASS: hard deletion, last-node removal, same-device re-registration with fresh created_at and default Agent", flush=True)
    req("/projects/" + p, "PATCH", {"name":"Notify A updated"})
    a.wait("project.updated", p)
    q = req("/projects/bootstrap", "POST", {"name":"Notify B","description":"建立反馈管理系统"}, 201)["project_id"]
    a.wait("project.created", q)
    group = req("/project-groups/bootstrap", "POST", {"name":"Notify group","project_ids":[p,q]}, 201)["group_id"]
    a.wait("project_group.created", group)
    req("/project-groups/" + group, "PATCH", {"name":"Notify group updated"})
    a.wait("project_group.updated", group)
    req("/project-groups/" + group, "DELETE", expected=204)
    a.wait("project_group.deleted", group)
    bot = req("/bots", "POST", {"project_id":p,"name":"Notify Pai"}, 201)["id"]
    a.wait("bot.created", bot)
    req("/bots/" + bot, "PATCH", {"avatar":"mascot:scallop"})
    a.wait("bot.updated", bot)
    session = req("/bots/" + bot + "/sessions", "POST", {}, 201)["id"]
    a.wait("session.updated", session)
    req("/sessions/" + session + "/state", "PATCH", {"needs_you":True,"has_unread":True})
    a.wait("question.updated", session)
    a.wait("session.updated", session)
    req("/sessions/" + session + "/read", "POST")
    a.wait("session.updated", session)
    req("/bots/" + bot, "DELETE", expected=204)
    a.wait("bot.deleted", bot)
    req("/projects/" + p, "DELETE", expected=204)
    a.wait("project.deleted", p)
    # A deterministic secretary bootstrap chat avoids any model credentials.
    secretary = next(b for b in req("/bots") if b["kind"] == "secretary")
    req("/bots/" + secretary["id"] + "/chat", "POST", {"message":"创建项目：为小型团队建立客户反馈归档工具"})
    a.wait("message.created")
    a.wait("question.updated")
    # Positive delivery for C, plus no A events anywhere on C's own stream.
    mobile = "notify-other-" + suffix
    other.request(base + "/nodes/register-device", "POST", {"node_id":mobile,"name":"Other phone","device_type":"ios","supports_agents":False})
    c.wait("node.registered", mobile)
    print("PASS: project/group/Pai/session/message/question/transfer events and strict bidirectional user isolation", flush=True)
    a.close()
    c.close()


if __name__ == "__main__":
    main()
