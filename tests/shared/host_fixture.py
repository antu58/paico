"""Loopback-only Host v1 for isolated local Gateway suites."""
import atexit
from functools import lru_cache
import secrets
import subprocess
import tempfile
import time
from contextlib import contextmanager
from pathlib import Path

from shared.api_common import bot_request, ready_bot

ROOT = Path(__file__).resolve().parents[2]


@lru_cache(None)
def fixture_binary(target):
    """Share only immutable executables within one invocation of verify_all."""
    build = tempfile.TemporaryDirectory(prefix="paico-build-")
    atexit.register(build.cleanup)
    runner = Path(build.name) / "runner"
    subprocess.run(["go", "build", "-o", runner, target], cwd=ROOT, check=True)
    return runner


def eventually(fn, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = fn()
        if value:
            return value
        time.sleep(.2)
    raise AssertionError("timed out")


@contextmanager
def device_fixture(owner):
    from login import API
    runner = fixture_binary("./tests/fixtures/chat/chat-queue-device-fixture.go")
    with tempfile.TemporaryDirectory(prefix="paico-host-") as tmp:
        user = owner.request("/api/me")["user_id"]
        with subprocess.Popen([runner, API, user], cwd=tmp, stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True) as process:
            try:
                process.stdin.write(owner.token + "\n")
                process.stdin.flush()
                node = process.stdout.readline().strip()
                assert node == "queue-test-device"
                eventually(lambda: owner.request("/api/v1/nodes/" + node)["host_ready"])
                if not owner.request("/api/v1/workspace")["onboarding"].get("first_bot_id"):
                    owner.request("/api/v1/bots/first", "POST", {"name":"Ella","host_node_id":node}, 201)
                yield node
            finally:
                process.stdin.close()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()


def create_bot(owner, node, name, purpose="隔离回环验收"):
    row = owner.request("/api/v1/bots", "POST", bot_request(node, name, purpose), 201)
    path = "/api/v1/bots/" + row["id"]
    return eventually(lambda: ready_bot(owner.request(path)))


def send(owner, bot, session, message, attachments=(), expected=202):
    return owner.request(f"/api/v1/bots/{bot}/chat", "POST", {
        "client_message_id": secrets.token_hex(16), "session_id": session, "message": message,
        "delivery": "queue", "attachment_ids": list(attachments)
    }, expected)


def reply(owner, ack):
    path = "/api/v1/sessions/" + ack["session_id"] + "/messages"
    return eventually(lambda: next((row for row in owner.request(path)["items"]
                                    if row.get("reply_to_message_id") == ack["message_id"]), None))
