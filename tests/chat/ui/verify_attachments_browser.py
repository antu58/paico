#!/usr/bin/env python3
"""Drive the attachment Chrome checks with an isolated registered account.

Start the isolated Gateway and Web before running the loopback Host fixture.
Test-only login tokens are written to a mode-0600 temporary file, never logged.
"""
import json
import os
from pathlib import Path
import secrets
import struct
import subprocess
import tempfile
import time
import zlib

from login import login_registered
from shared.host_fixture import device_fixture
from chat.api.verify_attachments import PNG, NOTE, PROJECT


def illustration():
    """A genuine PNG with a dashboard-like pattern for visual thumbnail QA."""
    w, h = 384, 224
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    rows = []
    for y in range(h):
        row = bytearray([0])
        for x in range(w):
            rgb = (24, 31, 43) if x < 76 else (242, 244, 249)
            if 90 <= x < 368 and 20 <= y < 204: rgb = (255, 255, 255)
            if 108 <= x < 345 and 38 <= y < 48: rgb = (82, 101, 214)
            if 108 <= x < 240 and 58 <= y < 64: rgb = (159, 168, 186)
            if 116 <= x < 340 and 83 <= y < 171:
                bar = (x - 116) // 28
                if (x - 116) % 28 < 18 and y >= 156 - (bar*17)%78: rgb = (87, 115, 224)
            if 12 <= x < 60 and 32 <= y < 184 and y % 28 < 8: rgb = (155, 166, 202)
            row.extend(rgb)
        rows.append(row)
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR",struct.pack(">IIBBBBB",w,h,8,2,0,0,0)) + chunk(b"IDAT",zlib.compress(b"".join(rows))) + chunk(b"IEND",b"")


def main():
    assert PROJECT.startswith("skiff-item149") or PROJECT == "paico-712", "Use the isolated attachment test stack"
    email = "attachments-chrome-" + secrets.token_hex(5) + "@skiff.test"
    owner = login_registered(email)
    with device_fixture(owner), tempfile.TemporaryDirectory(prefix="skiff-attachment-chrome-") as tmp:
        directory = Path(tmp)
        session = directory / "session.json"
        fd = os.open(session, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        with os.fdopen(fd, "w") as file:
            json.dump({"token":owner.token,"email":email,"expiresAt":int(time.time()*1000)+3600000},file)
        (directory/"pixel.png").write_bytes(PNG)
        (directory/"screenshot.png").write_bytes(illustration())
        (directory/"note.txt").write_bytes(NOTE + b"\n" + b"A" * 1024)
        subprocess.run(["node",str(Path(__file__).with_suffix(".cjs"))],check=True,env={**os.environ,"SKIFF_TEST_BROWSER_SESSION":str(session),"SKIFF_ATTACHMENT_FIXTURES":tmp})


if __name__ == "__main__":
    main()
