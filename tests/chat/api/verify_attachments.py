#!/usr/bin/env python3
"""Attachment lifecycle against an isolated stack using a loopback Host v1.
The assertions inspect only objects belonging to newly registered test users.
"""
import base64
import json
import os
import secrets
import subprocess
import urllib.error
from pathlib import Path

from login import API, Client, login_registered
from workspace.api.verify_notifications import Stream
from shared.host_fixture import create_bot, device_fixture, send, reply


PROJECT = os.environ.get("SKIFF_COMPOSE_PROJECT", "")
PNG = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAIAAAACCAIAAAD91JpzAAAAFElEQVR4nGP4z8DAAMIM////ZwAAHu8E/KPItPcAAAAASUVORK5CYII=")
NOTE = "attachment-document-marker: 橙色按钮".encode()
ROOT = "/var/lib/file-platform/files"


def raw(client, path, method="GET", data=None, headers=None, expected=200):
    import urllib.request
    request = urllib.request.Request(API + path, data, {**(headers or {}), **({"Authorization": "Bearer " + client.token} if client.token else {})}, method=method)
    try:
        response = client.opener.open(request, timeout=100)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        body = response.read()
        assert response.status in ((expected,) if isinstance(expected, int) else expected), (method, path, response.status)
        return body, response.headers


def upload(client, filename, content, mime, expected=201, **fields):
    boundary = "SkiffFixture" + secrets.token_hex(12)
    parts = [f'--{boundary}\r\nContent-Disposition: form-data; name="{name}"\r\n\r\n{value}\r\n'.encode() for name, value in fields.items()]
    parts += [f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="{filename}"\r\nContent-Type: {mime}\r\n\r\n'.encode(), content, f'\r\n--{boundary}--\r\n'.encode()]
    body, _ = raw(client, "/api/v1/attachments", "POST", b"".join(parts), {"Content-Type": "multipart/form-data; boundary=" + boundary}, expected)
    return json.loads(body)


def sql(statement):
    return subprocess.check_output(["docker", "exec", PROJECT+"-postgres-1", "psql", "-U", "bootstrap", "-d", "skiff", "-At", "-v", "ON_ERROR_STOP=1", "-c", statement], text=True).strip()


def object_id(attachment):
    key = attachment["id"]
    assert len(key) == 32 and all(c in "0123456789abcdef" for c in key)
    value = sql(f"SELECT file_object_id FROM session_attachments WHERE id='{key}'")
    assert value and all(c in "0123456789abcdef-" for c in value)
    return value


def physical_object(value):
    for path in (f"{ROOT}/objects/{value}", f"{ROOT}/large/objects/{value}"):
        if subprocess.run(["docker", "exec", PROJECT+"-file-service-1", "test", "-f", path], stdout=subprocess.DEVNULL).returncode == 0:
            return True
    return False


def assert_retained(value):
    # The local File Platform store persists permanent retentions; never print
    # metadata (which also contains unrelated credential hashes).
    state = json.loads(subprocess.check_output(["docker", "exec", PROJECT+"-file-service-1", "cat", ROOT+"/state.json"]))
    assert any(r["fileId"] == value and r.get("permanent") and not r.get("expiresAt") for r in state["retentions"].values())
    assert physical_object(value)


def main():
    assert PROJECT.startswith("skiff-item149") or PROJECT == "paico-712", "Use the isolated attachment test stack"
    suffix = secrets.token_hex(5)
    owner = login_registered(f"attachments-{suffix}@skiff.test")
    other = login_registered(f"attachments-other-{suffix}@skiff.test")
    uid = owner.request("/api/me")["user_id"]
    other.request("/api/me")
    with device_fixture(owner) as node:
        check_attachments(owner, other, uid, node)


def check_attachments(owner, other, uid, node):
    stream = Stream(owner, uid)
    stream.wait("ready")
    bot = create_bot(owner, node, "附件验收", "分析图片和文件")["id"]
    bp = f"/api/v1/bots/{bot}"
    owner.request(bp + "/topics")  # Reserve main before creating disposable topics.
    draft_path = lambda att: f'/api/v1/attachments/{att["id"]}'
    session_path = lambda sid: f"/api/v1/sessions/{sid}"


    def attachments(message):
        return message.get("attachments") or []

    try:
        draft_session = owner.request(bp+"/sessions", "POST", {}, 201)["id"]
        upload(owner, "orphan.png", PNG, "image/png", expected=400)
        upload_id = secrets.token_hex(16)
        draft = upload(owner, "pixel.png", PNG, "image/png", bot_id=bot, session_id=draft_session, client_upload_id=upload_id)
        assert upload(owner, "pixel.png", PNG, "image/png", session_id=draft_session, client_upload_id=upload_id)["id"] == draft["id"]
        assert owner.request(session_path(draft_session)+"/messages")["draft_attachments"][0]["id"] == draft["id"]
        assert next(s for s in owner.request("/api/v1/workspace")["sessions"] if s["id"] == draft_session)["draft_attachments"][0]["id"] == draft["id"]
        assert draft["kind"] == "image" and draft["size_bytes"] == len(PNG) and draft["content_url"] == draft_path(draft)+"/content"
        obj = object_id(draft)
        assert_retained(obj)
        stream.wait("attachment.updated", draft["id"])
        body, headers = raw(owner, draft["content_url"])
        assert body == PNG and headers["Content-Type"] == "image/png" and headers["X-Content-Type-Options"] == "nosniff" and "private" in headers["Cache-Control"]
        raw(other, draft["content_url"], expected=(403,404))
        raw(Client(), draft["content_url"], expected=401)
        other.request(draft_path(draft), "DELETE", expected=(403,404))
        owner.request(draft_path(draft), "DELETE", expected=204)
        stream.wait("attachment.updated", draft["id"])
        assert not physical_object(obj)
        print("PASS actual File Platform upload, permanent retention, SSE, Bearer content, account isolation, draft cancellation", flush=True)

        upload(owner, "oversize.bin", bytes(20*1024**2+1), "application/octet-stream", expected=413, session_id=draft_session)
        large = upload(owner, "multi-chunk.bin", bytes(12*1024**2), "application/octet-stream", session_id=draft_session)
        large_obj = object_id(large)
        assert physical_object(large_obj)
        owner.request(draft_path(large), "DELETE", expected=204)
        assert not physical_object(large_obj)
        owner.request(session_path(draft_session), "DELETE", expected=204)
        print("PASS single-file 20 MiB limit, 12 MiB multipart through real Gateway and File Platform chunks", flush=True)

        s1 = owner.request(bp+"/sessions", "POST", {}, 201)["id"]
        s2 = owner.request(bp+"/sessions", "POST", {}, 201)["id"]
        image = upload(owner, "pixel.png", PNG, "image/png", bot_id=bot, session_id=s1)
        blocked = send(owner, bot, s2, "", [image["id"]], (400,403,404,409))
        assert blocked.get("error") and not owner.request(session_path(s2)+"/messages")["items"]
        image_obj = object_id(image)
        def check_resources(sid, text, files):
            ack = send(owner, bot, sid, text, [f["id"] for f in files])
            resources = json.loads(reply(owner, ack)["content"])
            assert {(row["id"],row["filename"]) for row in resources} == {(f["id"],f["filename"]) for f in files}
            return ack["message"]

        check_resources(s1, "", [image])
        user = owner.request(session_path(s1)+"/messages")["items"][0]
        assert user["content"] == "" and attachments(user)[0]["id"] == image["id"]
        owner.request(draft_path(image), "DELETE", expected=(400,403,409))
        mixed_image = upload(owner, "pixel.png", PNG, "image/png", bot_id=bot, session_id=s2)
        note = upload(owner, "note.txt", NOTE, "text/plain", bot_id=bot, session_id=s2)
        objects = [object_id(mixed_image), object_id(note)]
        body, headers = raw(owner, note["content_url"])
        assert body == NOTE and headers["Content-Disposition"].startswith("attachment")
        first = check_resources(s2, "ATTACHMENT_FIRST", [mixed_image, note])
        assert reply(owner, send(owner, bot, s2, "ATTACHMENT_FOLLOWUP"))["content"] == "history-ok"
        snapshot = owner.request("/api/v1/workspace")
        messages = next(s["messages"] for s in snapshot["sessions"] if s["id"] == s2)
        assert {a["id"] for a in attachments(messages[0])} == {mixed_image["id"],note["id"]}
        assert {a["id"] for a in attachments(first)} == {mixed_image["id"],note["id"]}
        for obj in objects: assert_retained(obj)
        print("PASS pure image, mixed image/text file, Host v1 resource metadata, second-turn history, messages/workspace/chat metadata, cross-session binding rejection", flush=True)

        owner.request(session_path(s1), "DELETE", expected=204)
        stream.wait("attachment.updated", image["id"])
        assert not physical_object(image_obj)
        raw(owner, image["content_url"], expected=(403,404))
        s3 = owner.request(bp+"/sessions", "POST", {}, 201)["id"]
        unsent = upload(owner, "draft.txt", NOTE, "text/plain", bot_id=bot, session_id=s3)
        objects.append(object_id(unsent))
        file_only = upload(owner, "note.txt", NOTE, "text/plain", bot_id=bot, session_id=s3)
        objects.append(object_id(file_only))
        check_resources(s3, "", [file_only])
        owner.request(bp, "DELETE", expected=204)
        for obj in objects: assert not physical_object(obj)
        assert sql(f"SELECT count(*) FROM session_attachments WHERE user_id='{uid}'") == "0"
        print("PASS session delete and member cascade physically remove all objects including unsent drafts", flush=True)
    finally:
        stream.close()


if __name__ == "__main__":
    main()
