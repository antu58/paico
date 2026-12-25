"""Loopback-only iOS video fixture. Run with an isolated tests/.runs/<id> directory."""
import re
import subprocess
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path

run = Path(sys.argv[1]).resolve(strict=True)
if run.parent != Path("tests/.runs").resolve():
    sys.exit("Expected tests/.runs/<id>")
clip = run / "ios-preview.mp4"
if not clip.exists():
    subprocess.run(["ffmpeg", "-loglevel", "error", "-f", "lavfi", "-i",
                    "testsrc2=size=640x360:rate=24:duration=32", "-an", "-c:v", "libx264",
                    "-g", "24", "-preset", "ultrafast", "-movflags", "+faststart", str(clip)], check=True)
size = clip.stat().st_size


class Video(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_GET(self):
        if (self.path != "/api/v1/message-resources/a/files/f?preview=1" or
                self.headers.get("Authorization") != "Bearer synthetic" or self.headers.get("Cookie")):
            self.send_error(403)
            return
        match = re.fullmatch(r"bytes=(\d+)-(\d+)", self.headers.get("Range", ""))
        if not match:
            self.send_error(400)
            return
        start, end = map(int, match.groups())
        if not 0 <= start <= end < size:
            print("416", start, end, flush=True)
            self.send_response(416)
            self.send_header("Content-Range", f"bytes */{size}")
            self.end_headers()
            return
        print("206", start, end, flush=True)
        self.send_response(206)
        self.send_header("Content-Type", "video/mp4")
        self.send_header("Content-Range", f"bytes {start}-{end}/{size}")
        self.send_header("Content-Length", str(end - start + 1))
        self.send_header("Accept-Ranges", "bytes")
        self.send_header("Cache-Control", "private, no-store")
        self.end_headers()
        if end - start > 1024:
            time.sleep(0.25)  # Make seeks observable before loopback caches the whole clip.
        with clip.open("rb") as f:
            f.seek(start)
            try:
                self.wfile.write(f.read(end - start + 1))
            except (BrokenPipeError, ConnectionResetError):
                print("cancelled", start, end, flush=True)


with ThreadingHTTPServer(("127.0.0.1", 0), Video) as server:
    print(f"export TEST_RUNNER_FILE_PREVIEW_VIDEO={server.server_port},{size}", flush=True)
    server.serve_forever()
