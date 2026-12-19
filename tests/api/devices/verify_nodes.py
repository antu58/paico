#!/usr/bin/env python3
"""Real local Identity → Gateway → PostgreSQL → node-runner acceptance.

Uses temporary files, a temporary shell session and a loopback RFB fixture.
Optional trailing command runs with the authenticated test node still online
for browser acceptance (SKIFF_TEST_NODE, SKIFF_TEST_FILE, SKIFF_TEST_SESSION_SCRIPT).
"""
import contextlib
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import struct
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

from login import API, HERE, login_registered as login
from e2e.workspace.verify import check, eventually

ROOT = HERE.parent.parent
PREFIX = "/api/v1/transfers"
RFB_VERSION = b"RFB 003.008\n"


def binary(client, path, method="GET", data=None, headers=None, expected=200):
    request = urllib.request.Request(API + path, data, {
        "Authorization": "Bearer " + client.token,
        **(headers or {}),
    }, method=method)
    try:
        response = client.opener.open(request, timeout=30)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        assert response.status == expected, (method, path, response.status, expected)
        return response.read(), response.headers


def exact(conn, size):
    data = bytearray()
    while len(data) < size:
        part = conn.recv(size - len(data))
        if not part:
            raise EOFError()
        data.extend(part)
    return bytes(data)


@contextlib.contextmanager
def mock_vnc():
    """Minimal RFB 3.8 server with None security and a single raw image."""
    listener = socket.socket()
    listener.bind(("127.0.0.1", 0))
    listener.listen()
    listener.settimeout(.3)
    stop = threading.Event()
    handshake = threading.Event()

    def connect(conn):
        with conn:
            conn.settimeout(10)
            conn.sendall(RFB_VERSION)
            assert exact(conn, 12) == RFB_VERSION
            conn.sendall(b"\x01\x01")
            assert exact(conn, 1) == b"\x01"
            handshake.set()
            conn.sendall(b"\x00" * 4)
            exact(conn, 1)
            width, height = 160, 100
            pixel_format = struct.pack(">BBBBHHHBBBxxx", 32, 24, 0, 1, 255, 255, 255, 16, 8, 0)
            name = b"PaiCo VNC fixture"
            conn.sendall(struct.pack(">HH", width, height) + pixel_format + struct.pack(">I", len(name)) + name)
            while not stop.is_set():
                message = exact(conn, 1)[0]
                if message == 0:
                    exact(conn, 19)
                elif message == 2:
                    _, count = struct.unpack(">BH", exact(conn, 3))
                    exact(conn, count * 4)
                elif message == 3:
                    exact(conn, 9)
                    rectangle = struct.pack(">HHHHi", 0, 0, width, height, 0)
                    conn.sendall(b"\x00\x00\x00\x01" + rectangle + b"\x40\x80\x20\x00" * width * height)
                elif message == 4:
                    exact(conn, 7)
                elif message == 5:
                    exact(conn, 5)
                else:
                    return

    def serve():
        while not stop.is_set():
            try:
                conn, _ = listener.accept()
            except TimeoutError:
                continue
            except OSError:
                return
            try:
                connect(conn)
            except (EOFError, OSError):
                continue

    thread = threading.Thread(target=serve, daemon=True)
    thread.start()
    try:
        yield "127.0.0.1:" + str(listener.getsockname()[1]), handshake
    finally:
        stop.set()
        listener.close()
        thread.join(timeout=2)


WS_CLIENT = """
import { readFileSync } from 'node:fs';
const options = JSON.parse(readFileSync(0, 'utf8'));
const ws = new WebSocket(options.url, options.kind === 'desktop' ? ['binary'] : []);
ws.binaryType = 'arraybuffer';
let passed = false, collected = '', receive = Buffer.alloc(0), phase = 0;
const timer = setTimeout(() => { ws.close(); process.exit(1); }, 15000);
function finish() { passed = true; clearTimeout(timer); ws.close(); }
ws.addEventListener('open', () => {
  if (options.kind === 'terminal') {
    ws.send(JSON.stringify({type:'terminal_resize', rows:30, cols:100}));
    ws.send(JSON.stringify({type:'terminal_input', data:Buffer.from('echo SKIFF_PTY_OK\\r').toString('base64')}));
  }
});
ws.addEventListener('message', ({data}) => {
  if (options.kind === 'terminal') {
    const frame = JSON.parse(data);
    if (frame.type === 'terminal_output') collected += Buffer.from(frame.data, 'base64').toString();
    if (/(?:\\r?\\n)SKIFF_PTY_OK(?:\\r?\\n)/.test(collected)) finish();
    return;
  }
  receive = Buffer.concat([receive, Buffer.from(data)]);
  if (phase === 0 && receive.length >= 12) {
    if (receive.subarray(0,12).toString() !== 'RFB 003.008\\n') process.exit(2);
    ws.send(receive.subarray(0,12)); receive = receive.subarray(12); phase = 1;
  }
  if (phase === 1 && receive.length >= 2) {
    if (!receive.subarray(0,2).equals(Buffer.from([1,1]))) process.exit(3);
    ws.send(Buffer.from([1])); receive = receive.subarray(2); phase = 2;
  }
  if (phase === 2 && receive.length >= 4) {
    if (!receive.subarray(0,4).equals(Buffer.alloc(4))) process.exit(4);
    finish();
  }
});
ws.addEventListener('error', () => { clearTimeout(timer); process.exit(5); });
ws.addEventListener('close', () => process.exit(passed ? 0 : 6));
"""


def websocket_check(owner, node, kind):
    ticket = owner.request("/api/v1/nodes/" + node + "/session-ticket", "POST", {"kind": kind}, 201)["ticket"]
    url = API.replace("http://", "ws://") + "/ws/" + kind + "/" + node + "?ticket=" + ticket
    subprocess.run(["node", "--input-type=module", "-e", WS_CLIENT],
                   input=json.dumps({"url": url, "kind": kind}), text=True, check=True)
    # Single-use ticket cannot be used for a second upgrade.
    rejected = subprocess.run(["node", "--input-type=module", "-e", WS_CLIENT],
                              input=json.dumps({"url": url, "kind": kind}), text=True)
    assert rejected.returncode in (5, 6)


@contextlib.contextmanager
def runner(binary_path, tmp, user, user_id, node, name, vnc, allowed):
    state = tmp / (node + "-state")
    received = tmp / (node + "-received")
    received.mkdir()
    config = tmp / (node + ".json")
    config.write_text(json.dumps({
        "server": API, "user_id": user_id, "node_id": node, "name": name,
        "device_type": "desktop", "state_dir": str(state),
        "allowed_repos": [str(allowed)], "engines": {},
    }))
    process = subprocess.Popen([str(binary_path), "-config", str(config)], env={
        **os.environ, "SKIFF_TOKEN": user.token, "SKIFF_RECEIVED_DIR": str(received),
        "SKIFF_ENABLE_REMOTE_DESKTOP": "true", "SKIFF_VNC_ADDR": vnc,
        "SKIFF_ENABLE_TERMINAL": "true", "SHELL": "/bin/sh", "SKIFF_STUN_URLS": "",
    })
    try:
        yield received
    finally:
        process.terminate()
        try:
            process.wait(timeout=10)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()
            raise AssertionError("node-runner failed to stop cleanly")


def main(browser_command):
    suffix = secrets.token_hex(5)
    email = "device-owner-" + suffix + "@skiff.test"
    owner, other = login(email), login("device-other-" + suffix + "@skiff.test")
    user_id = owner.request("/api/me")["user_id"]
    base = "/api/v1"
    mobile = owner.request("/api/v1/nodes/register-device", "POST", {
        "node_id": "test-ios", "name": "Test iPhone", "device_type": "ios",
        "supports_file_transfer": True, "supports_agents": False, "mcp_capabilities": [],
    })
    assert mobile["online"] and mobile["device_type"] == "ios" and not mobile["supports_agents"]
    owner.request("/api/v1/nodes/register-device", "POST", {
        "node_id": "test-ios", "name": "Test iPhone", "device_type": "ios",
        "supports_file_transfer": True,
    })
    other.request("/api/v1/nodes/register-device", "POST", {
        "node_id": "test-ios", "name": "Other", "device_type": "ios",
    })
    assert next(n for n in owner.request(base+"/nodes") if n["node_id"]=="test-ios")["name"]=="Test iPhone"
    check("authenticated device registration, refresh and owner isolation")

    with tempfile.TemporaryDirectory(prefix="skiff-node-e2e-") as directory, mock_vnc() as (vnc, handshake):
        tmp = Path(directory).resolve()
        repo = tmp / "approved"
        repo.mkdir()
        fixture = tmp / "skiff-node-fixture.bin"
        half = 1 << 20
        payload = secrets.token_bytes(2 * half)
        fixture.write_bytes(payload)
        executable = tmp / "node-runner"
        subprocess.run(["go", "build", "-o", str(executable), "./node-runner"], cwd=ROOT, check=True)
        target, source = "test-desktop", "test-source"
        with runner(executable, tmp, owner, user_id, target, "Node capability fixture", vnc, repo) as received, \
                runner(executable, tmp, owner, user_id, source, "Source fixture", vnc, repo):
            def connected():
                nodes = owner.request(base + "/nodes")
                return all(any(n["node_id"] == node and n["online"] and n["supports_file_transfer"]
                               and n["supports_terminal"] and n["supports_remote_desktop"] for n in nodes)
                           for node in (target, source))
            eventually(connected)
            (received / fixture.name).write_bytes(b"existing-name")
            metadata = {
                "file_name": fixture.name, "file_size": len(payload),
                "sha256": hashlib.sha256(payload).hexdigest(),
                "target_node_id": target,
            }
            initial = owner.request("/api/me")["cloud_storage"]["used_bytes"]
            # A REST-only device is not a viable P2P target; node WS must be online.
            offline = owner.request(PREFIX, "POST", {**metadata,"target_node_id":"test-ios"},409)
            assert offline["code"]=="NODE_OFFLINE"
            transfer = owner.request(PREFIX, "POST", metadata, 201)
            path=PREFIX+"/"+transfer["id"]
            assert transfer["status"]=="connecting"
            other.request(path, expected=404)
            failed=owner.request(path+"/fail","POST",{})
            assert failed["status"]=="failed" and "点对点直连失败" in failed["error_message"]
            assert owner.request("/api/me")["cloud_storage"]["used_bytes"]==initial
            assert any(r["id"]==transfer["id"] for r in owner.request(PREFIX+"?node_id="+target))
            absent = owner.request(base+"/nodes/"+target+"/agents","POST",{"engine":"custom","name":"Unsupported"},400)
            assert absent.get("error")
            check("P2P session metadata, offline refusal, owner isolation and zero cloud usage")
            other.request("/api/v1/nodes/" + target + "/session-ticket",
                          "POST", {"kind": "terminal"}, 403)
            websocket_check(owner, target, "terminal")
            check("actual PTY echo, resize, close and single-use session ticket")
            websocket_check(owner, target, "desktop")
            assert handshake.is_set()
            check("RFB handshake over binary WebSocket in both directions")
            if browser_command:
                session_script = tmp / "browser-session.js"
                auth = json.dumps({"token": owner.token, "email": email, "expiresAt": int((time.time() + 3600) * 1000)})
                # The token is issued by real Identity login above. Load it in
                # the isolated browser without repeating the email-code cooldown.
                fd = os.open(session_script, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
                with os.fdopen(fd, "w") as stream:
                    stream.write("if (location.hostname === '127.0.0.1') sessionStorage.setItem('skiff.auth.session', " + json.dumps(auth) + ");")
                subprocess.run(browser_command, env={
                    **os.environ, "SKIFF_TEST_EMAIL": email, "SKIFF_TEST_NODE": "Node capability fixture",
                    "SKIFF_TEST_FILE": str(fixture),
                    "SKIFF_TEST_SESSION_SCRIPT": str(session_script),"SKIFF_TEST_NODE_ID":target, "SKIFF_TEST_SOURCE_ID":source,
                }, check=True)
                rows=owner.request(PREFIX+"?node_id="+target)
                row=next(r for r in rows if r["status"]=="completed" and r["file_name"]==fixture.name)
                assert Path(row["saved_path"]).read_bytes()==payload
                assert (received/fixture.name).read_bytes()==b"existing-name"
                assert Path(row["saved_path"]).name!=fixture.name
                assert owner.request("/api/me")["cloud_storage"]["used_bytes"]==initial
                check("Chrome → real Pion runner: exact bytes, collision preserved, zero cloud bytes")
    print("ALL NODE CAPABILITY CHECKS PASSED", flush=True)


if __name__ == "__main__":
    main(sys.argv[1:])
