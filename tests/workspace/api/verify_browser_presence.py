#!/usr/bin/env python3
"""Actual local Gateway/Identity/notification browser presence, no token output."""
import json
import secrets
import time
import urllib.request

from login import API, login_registered

email = "browser-presence-" + secrets.token_hex(5) + "@skiff.test"
client = login_registered(email)
person = client.request("/api/me")
node_id = "browser-" + secrets.token_hex(16)
base_headers = {"Authorization": "Bearer " + client.token, "Accept": "text/event-stream"}
opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))

def subscribe(headers):
    response = opener.open(urllib.request.Request(API + "/notifications/stream", headers=headers), timeout=12)
    assert response.headers["Content-Type"].startswith("text/event-stream")
    return response

def wait_event(stream, event_type, resource=None):
    event, data = "", []
    for raw in stream:
        line = raw.decode().rstrip("\r\n")
        if line.startswith("event: "):
            event = line[7:]
        elif line.startswith("data: "):
            data.append(line[6:])
        elif not line:
            if data and event == event_type:
                value = json.loads("\n".join(data))
                if resource is None or value.get("resource_id") == resource:
                    return value
            event, data = "", []
    raise AssertionError("missing SSE event: " + event_type)

with subscribe(base_headers) as observer:
    wait_event(observer, "ready")
    with subscribe({**base_headers, "X-Skiff-Browser-Id": node_id.removeprefix("browser-"), "X-Skiff-Browser-Name": "Chrome / macOS"}) as browser:
        wait_event(browser, "ready")
        event = wait_event(observer, "node.updated", node_id)
        assert event["user_id"] == person["user_id"]
        node = next(n for n in client.request("/api/v1/nodes") if n["node_id"] == node_id)
        assert node["name"] == "Chrome · macOS" and node["ephemeral"] and node["online"]
        assert not any(node[key] for key in ("supports_agents", "supports_file_transfer", "supports_terminal", "supports_remote_desktop"))
    closed = time.monotonic()
    wait_event(observer, "node.deleted", node_id)
    elapsed = time.monotonic() - closed
    assert elapsed < 10
    assert all(n["node_id"] != node_id for n in client.request("/api/v1/nodes"))
    print(f"PASS: real local Gateway SSE browser presence, event broadcast and automatic disappearance in {elapsed:.2f}s")
assert client.request("/api/logout", "POST", expected=200, headers={"Origin": API})["status"] == "revoked"
print("PASS: backend logout revokes the test session")
