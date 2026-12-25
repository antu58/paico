"""Use the packaged site, never a source-tree substitute for missing assets."""
from pathlib import Path
import struct
import subprocess

ROOT = Path(__file__).resolve().parents[3]
FIRST = "/jelly-avatar/first-pai.png"
PNG = (ROOT / "packages" / FIRST[1:]).read_bytes()


def extract_site(html, dockerfile, *options):
    image = subprocess.check_output(
        ["docker", "buildx", "build", "--load", "-q", "-f", dockerfile, *options, "."], cwd=ROOT, text=True).strip()
    container = subprocess.check_output(["docker", "create", image], text=True).strip()
    try:
        subprocess.run(["docker", "cp", container + ":/usr/share/nginx/html", html], check=True)
    finally:
        subprocess.run(["docker", "rm", container], check=True, stdout=subprocess.DEVNULL)
    data = (html / FIRST[1:]).read_bytes()
    assert data == PNG and data.startswith(b"\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
    assert struct.unpack(">II", data[16:24]) == (256, 256)
    print("PASS:", image, FIRST, "256x256, source bytes match", flush=True)
