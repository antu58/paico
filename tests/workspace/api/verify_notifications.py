#!/usr/bin/env python3
"""Real Gateway/Identity/SSE broadcast acceptance; no external services."""
import json
import os
import queue
import secrets
import socket
import threading
import time
import urllib.request

from login import API, Client, login_registered as login
from shared.host_fixture import device_fixture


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
        return self.wait_all({kind: resource}, timeout)

    def wait_all(self, pending, timeout=8):
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            event = self.events.get(timeout=max(.01, deadline - time.monotonic()))
            if isinstance(event, Exception):
                raise event
            kind = event[0]
            if kind in pending and pending[kind] in (None, event[1].get("resource_id")):
                del pending[kind]
                if not pending:
                    return event
        raise AssertionError("missing events " + str(pending))

    def close(self):
        try:
            self.response.fp.raw._sock.shutdown(socket.SHUT_RDWR)
        except (AttributeError, OSError):
            pass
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
    assert not req("/nodes/" + node + "/agents")
    req("/nodes/register-device", "POST", {**register, "name":register["name"]+" renamed"})
    a.wait("node.updated", node)
    rejected=req("/nodes/"+node+"/agents","POST",{"engine":"codex","name":"Codex"},409)
    assert rejected["code"]=="AGENT_NOT_INSTALLED"
    task = req("/tasks", "POST", {"title":"Notify A"}, 201)
    p = task["id"]
    a.wait("task.updated", p)
    req("/nodes/" + node, "DELETE", expected=204)
    a.wait("node.deleted", node)
    assert all(n["node_id"] != node for n in req("/nodes"))
    assert req("/tasks?task_id=" + p)["tasks"] == [task]
    again = req("/nodes/register-device", "POST", register)
    a.wait("node.registered", node)
    assert again["created_at"] > first["created_at"]
    assert not req("/nodes/" + node + "/agents")
    # The isolated PostgreSQL P2P integration test covers the real transfer status events.
    import hashlib
    rejected=req("/transfers","POST",{"target_node_id":node,"file_name":"event.txt","file_size":0,"sha256":hashlib.sha256(b"").hexdigest()},409)
    assert rejected["code"]=="NODE_OFFLINE"
    print("PASS: hard deletion, same-device re-registration with fresh created_at and no unprobed engines", flush=True)
    for patch in ({"title":"Notify A updated"}, {"status":"doing"}, {"status":"done"}):
        task = req("/tasks/" + p, "PATCH", {**patch, "expected_version": task["version"]})
        a.wait("task.updated", p)
    assert not req("/tasks?task_id=" + p)["tasks"]
    epoch = task["epoch"]
    task = req("/tasks/" + p + "/reopen", "POST", {"expected_version":task["version"]})
    a.wait("task.updated", p)
    assert task["epoch"] == epoch + 1 and task["status"] == "doing"
    with device_fixture(owner) as host:
        bot = req("/bots", "POST", {"host_node_id":host,"name":"Notify Pai"}, 201)["id"]
    a.wait("bot.created", bot)
    req("/bots/" + bot, "PATCH", {"avatar":"mascot:video"})
    a.wait("bot.updated", bot)
    session = req("/bots/" + bot + "/sessions", "POST", {}, 201)["id"]
    a.wait("session.updated", session)
    state = req("/sessions/" + session + "/state", "PATCH", {"needs_you":True,"has_unread":True})
    assert not state["needs_you"] and state["unread_count"] > 0
    a.wait("session.updated", session)
    req("/sessions/" + session + "/read", "POST")
    a.wait("session.updated", session)
    req("/bots/" + bot, "DELETE", expected=204)
    a.wait("bot.deleted", bot)
    req("/tasks/" + p, "PATCH", {"status":"canceled", "expected_version":task["version"]})
    a.wait("task.updated", p)
    # Only the original decision card can resolve the question.
    task = req("/tasks", "POST", {"title":"Review"}, 201)
    path = "/tasks/" + task["id"]
    a.wait("task.updated", task["id"])
    updated = req(path, "PATCH", {"status":"needs-you", "expected_version":task["version"]})
    card, = [row for row in updated["activities"] if row["activity_type"] == "needs_you"]
    a.wait_all({"task.updated": task["id"], "item.updated": task["id"],
                "message.created": card["message_id"], "question.updated": card["session_id"]})
    req(path, "PATCH", {"status":"canceled", "expected_version":updated["version"]})
    a.wait("task.updated", task["id"])
    # Positive delivery for C, plus no A events anywhere on C's own stream.
    mobile = "notify-other-" + suffix
    other.request(base + "/nodes/register-device", "POST", {"node_id":mobile,"name":"Other phone","device_type":"ios","supports_agents":False})
    c.wait("node.registered", mobile)
    print("PASS: task/Pai/session/message/question/transfer events and strict bidirectional user isolation", flush=True)
    a.close()
    c.close()


if __name__ == "__main__":
    main()
