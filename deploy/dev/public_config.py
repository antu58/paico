"""Public origin and edge config. No secret files or network access required."""
import json
import os
from pathlib import Path
import re
from urllib.parse import urlsplit

HERE = Path(__file__).resolve().parent
LOCAL = HERE.parents[1] / "skiff.local.json"
DEFAULT_ORIGIN = "https://paico.example.com"


def public_origin(explicit=None):
    value = explicit or os.environ.get("SKIFF_PUBLIC_ORIGIN", "").strip()
    if not value and LOCAL.is_file():
        config = json.loads(LOCAL.read_text(encoding="utf-8"))
        if not isinstance(config, dict) or not isinstance(config.get("deploy_public_origin", ""), str):
            raise SystemExit("Invalid deploy_public_origin in skiff.local.json")
        value = config.get("deploy_public_origin", "").strip()
    origin = (value or DEFAULT_ORIGIN).rstrip("/")
    # Used verbatim in Nginx directives and Compose; allow only an HTTPS
    # DNS hostname or IPv4 literal and an optional valid port.
    match = re.fullmatch(r"https://([A-Za-z0-9.-]+)(?::([1-9][0-9]{0,4}))?", origin)
    if (not match or (match[2] and int(match[2]) > 65535)
            or any(not label or label.startswith("-") or label.endswith("-")
                   for label in match[1].split("."))):
        raise SystemExit("SKIFF_PUBLIC_ORIGIN must be an HTTPS origin")
    return origin.lower().removesuffix(":443")


def render_edge(origin, extra=""):
    url = urlsplit(public_origin(origin))
    return ((HERE / "nginx.conf.tmpl").read_text(encoding="utf-8")
            .replace("@HOST@", url.hostname)
            .replace("@PUBLIC_AUTHORITY@", url.netloc)
            .replace("@PUBLIC_PORT@", str(url.port or 443))
            .replace("@EXTRA_SERVER_BLOCKS@", extra))
