#!/usr/bin/env python3
"""Real local Gateway/Identity/Pi/Notification queue acceptance, optionally
through two independent Chrome profiles. Only run against a dedicated local
Compose project with a clean test database and no real model credentials.
"""
import concurrent.futures
import contextlib
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import time
import urllib.request

from login import API, HERE, Client, login_registered as login
from model_fixture import managed_model
from verify import check, eventually
from verify_notifications import Stream

COMPOSE = ["docker", "compose", "-p", os.environ["SKIFF_COMPOSE_PROJECT"],
           "-f", str(HERE / "docker-compose.yml"), "--env-file",
           os.environ.get("SKIFF_LOCAL_ENV_FILE", str(HERE / ".env"))]
BASE = "/api/v1"


def verify_api(owner, bot, session, worker):
    chat = BASE + "/bots/" + bot + "/chat"
    sp = BASE + "/sessions/" + session
    reader = Client(owner.token)
    account = owner.request("/api/me")["user_id"]
    a, b = Stream(owner, account, "chat-stream-v1"), Stream(reader, account, "chat-stream-v1")
    a.wait("ready")
    b.wait("ready")

    def send(text, expected, delivery="queue", attachments=()):
        return Client(owner.token).request(chat, "POST", {
            "session_id": session, "message": text, "delivery": delivery,
            "attachment_ids": list(attachments)
        }, expected)

    def upload():
        # Stage a real File Platform attachment before the generation starts.
        boundary = "queue-" + secrets.token_hex(16)
        data = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"bot_id\"\r\n\r\n{bot}\r\n"
                f"--{boundary}\r\nContent-Disposition: form-data; name=\"session_id\"\r\n\r\n{session}\r\n"
                f"--{boundary}\r\nContent-Disposition: form-data; name=\"file\"; filename=\"queue-note.txt\"\r\n"
                f"Content-Type: text/plain\r\n\r\nQueue attachment fixture.\r\n--{boundary}--\r\n").encode()
        req = urllib.request.Request(API + BASE + "/attachments", data, {
            "Authorization": "Bearer " + owner.token,
            "Content-Type": "multipart/form-data; boundary=" + boundary
        }, method="POST")
        with owner.opener.open(req, timeout=30) as result:
            assert result.status == 201
            return json.load(result)["id"]

    def rows():
        return reader.request(sp + "/messages")["items"]

    def status(message):
        return next((r["status"] for r in rows() if r["id"] == message), None)

    def wait_event_both(kind, resource, operation=None):
        for stream in (a, b):
            deadline = time.monotonic() + 15
            while True:
                _, event, _ = stream.wait(kind, resource, timeout=max(.01, deadline - time.monotonic()))
                if operation is None or event.get("payload", {}).get("operation") == operation:
                    break

    def assert_interruption_events(stream, old_turn, new_turn):
        seen = set()
        deadline = time.monotonic() + 15
        while len(seen) < 2:
            item = stream.events.get(timeout=max(.01, deadline - time.monotonic()))
            if isinstance(item, Exception):
                raise item
            kind, event, _ = item
            payload = event.get("payload", {})
            if event.get("resource_id") != session:
                continue
            if kind == "chat.stream.end" and payload.get("turn_id") == old_turn:
                assert payload.get("status") == "canceled" and payload.get("message_id")
                seen.add("cancel")
            if kind == "chat.stream.start" and payload.get("turn_id") == new_turn:
                assert payload.get("seq") == 0
                seen.add("start")

    def live():
        streams = reader.request(BASE + "/workspace/streams")["streams"]
        return next((r for r in streams if r["session_id"] == session), None)

    def partial(word):
        s = live()
        return s if s and word in s.get("text", "") else None

    try:
        attachment = upload()
        with concurrent.futures.ThreadPoolExecutor(max_workers=1) as pool:
            alpha = pool.submit(send, "SKIFF_QUEUE_LONG_ALPHA", 409)
            first = eventually(lambda: partial("Alpha"), 20)
            old_turn = first["turn_id"]
            canceled = send("Cancel this queued input", 202, attachments=[attachment])
            bravo = send("SKIFF_QUEUE_LONG_BRAVO", 202)
            assert canceled["queued"] and bravo["queued"]
            assert canceled["message"]["status"] == bravo["message"]["status"] == "queued"
            assert canceled["message"]["attachments"][0]["id"] == attachment
            wait_event_both("session.updated", session)
            assert status(canceled["message_id"]) == status(bravo["message_id"]) == "queued"
            check("HTTP 202 queues real user IDs and two SSE subscribers receive changes")
            owner.request(sp + "/queue/" + canceled["message_id"], "DELETE", expected=204)
            wait_event_both("message.created", canceled["message_id"], "delete")
            assert status(canceled["message_id"]) is None
            reader.request(BASE + "/attachments/" + attachment + "/content", expected=404)
            check("Queued cancellation removes the authoritative message and its File Platform attachment")
            selected = owner.request(sp + "/queue/" + bravo["message_id"] + "/interrupt", "POST", expected=202)
            assert not selected["queued"] and selected["message_id"] == bravo["message_id"]
            assert selected["message"]["status"] == "sending"
            assert selected["session"]["active_turn_id"] != old_turn
            alpha.result(timeout=30)
            second = eventually(lambda: partial("Bravo"), 20)
            assert second["turn_id"] == selected["session"]["active_turn_id"]
            stopped = [r for r in rows() if r.get("interrupted")]
            assert len(stopped) == 1 and "Alpha" in stopped[0]["content"]
            owner.request(sp + "/stop", "POST", {"turn_id": old_turn})
            assert live()["turn_id"] == second["turn_id"]
            for stream in (a, b):
                assert_interruption_events(stream, old_turn, second["turn_id"])
            check("Selected interrupt persists partial Alpha, starts Bravo with a new turn, stale stop is harmless")
            tail = send("SKIFF_QUEUE_SHORT_AFTER_STOP", 202)
            assert tail["queued"]
            stop = owner.request(sp + "/stop", "POST", {"turn_id": second["turn_id"]})
            assert stop["stopped_turn_id"] == second["turn_id"] and stop["interrupted_message_id"]
            assert stop["session"]["status"] == "running" and not stop["session"].get("active_turn_id")
            assert reader.request(BASE + "/workers/" + worker)["status"] in ("queued", "running")
            assert status(bravo["message_id"]) == "sent"
            assert len([r for r in rows() if r.get("interrupted")]) == 2
            check("Stop persists partial Bravo and leaves the independent device task running")
            eventually(lambda: status(tail["message_id"]) == "sent", 20)
            assert any(r.get("reply_to_message_id") == tail["message_id"] and not r.get("interrupted") for r in rows())
            check("Pure stop keeps the queued tail and automatically drains it")
            assert send("SKIFF_QUEUE_SHORT", 200)["text"] == "Short reply completed."
            check("New input while only background task runs executes immediately, not queued")
    finally:
        # Wake the two reader threads before closing their test connections.
        for stream in (a, b):
            try:
                stream.response.fp.raw._sock.shutdown(socket.SHUT_RDWR)
            except (AttributeError, OSError):
                pass
            stream.close()


@contextlib.contextmanager
def device_fixture(owner, user_id):
    # A real authenticated device connection reports progress without touching
    # the user's machine or holding the cloud worker's storage-writer lease.
    with tempfile.TemporaryDirectory(prefix="skiff-queue-device-") as tmp:
        runner = Path(tmp) / "device"
        subprocess.run(["go", "build", "-o", str(runner), str(HERE / "chat-queue-device-fixture.go")],
                       cwd=HERE.parent.parent, check=True)
        process = subprocess.Popen([str(runner), API, user_id],
                                   env={**os.environ, "SKIFF_TEST_TOKEN": owner.token},
                                   stdout=subprocess.PIPE, text=True)
        try:
            assert process.stdout.readline().strip() == "READY", "test device failed to register"
            yield
        finally:
            process.terminate()
            process.wait(timeout=10)


def main():
    with managed_model(COMPOSE, "queue-fixture", "queue-test", 19892,
                       (HERE / "chat-queue-provider-fixture.mjs").read_text()):
        email = "queue-" + secrets.token_hex(5) + "@skiff.test"
        owner = login(email)
        user_id = owner.request("/api/me")["user_id"]
        with device_fixture(owner, user_id):
            eventually(lambda: any(n["node_id"] == "queue-test-device" and n["online"]
                                   for n in owner.request(BASE + "/nodes")), 30)
            bot = owner.request(BASE + "/bots", "POST", {
                "name": "Queue acceptance", "model": "queue-fixture/queue-test",
            }, 201)["id"]
            session = owner.request(BASE + "/bots/" + bot + "/sessions", "POST", {}, 201)["id"]
            owner.request(BASE + "/bots/" + bot + "/chat", "POST", {
                "session_id": session, "message": "SKIFF_QUEUE_TEST_DISPATCH"
            })
            worker = eventually(lambda: next((w for w in owner.request(BASE + "/workers")
                                               if w.get("session_id") == session and w["status"] == "running"), None), 15)
            check("Authenticated fixture device task is running in the real chat")
            try:
                if os.environ.get("SKIFF_WEB_URL"):
                    with tempfile.TemporaryDirectory(prefix="skiff-queue-browser-") as tmp:
                        config = Path(tmp) / "config.json"
                        fd = os.open(config, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
                        with os.fdopen(fd, "w") as f:
                            json.dump({
                                "api": API, "bot": bot, "session": session, "worker": worker["id"],
                                "auth": {"token": owner.token, "email": email,
                                         "expiresAt": int(time.time()*1000)+600_000}
                            }, f)
                        subprocess.run(["node", str(HERE / "verify_chat_queue_browser.cjs"), str(config)], check=True)
                else:
                    verify_api(owner, bot, session, worker["id"])
            finally:
                owner.request(BASE + "/sessions/" + session + "/stop", "POST", {"cancel_queued": True})
                if owner.request(BASE + "/workers/" + worker["id"])["status"] in ("queued", "running"):
                    owner.request(BASE + "/workers/" + worker["id"] + "/cancel", "POST")
        check("CHAT QUEUE ACCEPTANCE PASSED")


if __name__ == "__main__":
    main()
