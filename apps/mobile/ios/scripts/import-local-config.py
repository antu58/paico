#!/usr/bin/env python3
"""Create an optional Xcode override without touching existing signing settings."""
import json
from pathlib import Path
import re
from urllib.parse import urlsplit

ios = Path(__file__).resolve().parents[1]
source = ios.parents[2] / "skiff.local.json"
target = ios / "Config/Local.xcconfig"
if not source.is_file():
    raise SystemExit("Create skiff.local.json at the repository root first")
config = json.loads(source.read_text(encoding="utf-8"))
if not isinstance(config, dict):
    raise SystemExit("Expected a JSON object in skiff.local.json")
lines = []
if bundle := config.get("apple_bundle_id"):
    if not isinstance(bundle, str) or not re.fullmatch(r"[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+", bundle):
        raise SystemExit("Invalid apple_bundle_id")
    lines.append("SKIFF_BUNDLE_ID = " + bundle)
if origin := config.get("gateway_origin"):
    if not isinstance(origin, str):
        raise SystemExit("Invalid gateway_origin")
    origin = origin.strip().rstrip("/")
    match = re.fullmatch(r"https?://(?:[A-Za-z0-9.-]+|\[::1\])(?::([1-9][0-9]{0,4}))?", origin)
    if not match or (match[1] and int(match[1]) > 65535):
        raise SystemExit("Invalid gateway_origin")
    url = urlsplit(origin)
    if url.scheme == "http" and url.hostname not in ("localhost", "127.0.0.1", "::1"):
        raise SystemExit("HTTP requires loopback")
    lines.append("SKIFF_GATEWAY_ORIGIN = " + origin.replace("://", ":/$()/"))
if not lines:
    raise SystemExit("Set apple_bundle_id or gateway_origin first")
try:
    with target.open("x", encoding="utf-8") as file:
        file.write("\n".join(lines) + "\n")
except FileExistsError:
    raise SystemExit("Config/Local.xcconfig already exists; update it locally")
