"""Render resource secrets and the Bot runtime/Worker proxy-only environment."""
import fcntl
import os
from pathlib import Path
import re
import secrets
import shlex
import tempfile

_PROXY = re.compile(r"^(?:export\s+)?(?:https?_proxy|all_proxy|no_proxy)\s*=", re.I)
_NO_PROXY = re.compile(r"^(?:export\s+)?no_proxy\s*=", re.I)
_INTERNAL_HOSTS = ("skiff-server", "skiff-resource", "skiff-bot-runtime", "skiff-cloud-node", "127.0.0.1", "localhost", "::1")


def prepare_resource_env(directory: Path, envfile: Path):
    with envfile.open("r+") as output:
        fcntl.flock(output, fcntl.LOCK_EX)
        original = output.read()
        existing = dict(line.split("=", 1) for line in original.splitlines()
                        if "=" in line and not line.startswith("#"))
        missing = [name for name in ("RESOURCE_SERVICE_SECRET", "RESOURCE_ENCRYPTION_KEY", "CLOUD_NODE_SECRET")
                   if not existing.get(name)]
        additions = {name: secrets.token_hex(32) for name in missing}
        if not existing.get("BOT_RUNTIME_SECRET"):
            # Copy the existing dotenv value verbatim, including any quoting.
            # Keep the legacy entry so a rollback can still authenticate.
            additions["BOT_RUNTIME_SECRET"] = existing.get("PI_RUNTIME_SECRET") or secrets.token_hex(32)
        if additions and original and not original.endswith("\n"):
            output.write("\n")
        for name, value in additions.items():
            output.write(f"{name}={value}\n")
    # Keep the source private and preserve Compose quoting for proxy URLs.
    source = directory / "pi-llm.env"
    if not source.exists():
        source.touch(mode=0o600, exist_ok=True)
    lines = []
    bypass = list(_INTERNAL_HOSTS)
    for line in source.read_text().splitlines():
        line = line.lstrip()
        if _NO_PROXY.match(line):
            # Retain operator-defined bypass hosts in both spellings, since
            # different CLI clients prefer different cases.
            value = line.split("=", 1)[1]
            bypass.extend(host.strip() for host in " ".join(shlex.split(value, comments=True)).split(",") if host.strip())
        elif _PROXY.match(line):
            lines.append(line)
    hosts = ",".join(dict.fromkeys(bypass))
    lines.extend([f"NO_PROXY={hosts}", f"no_proxy={hosts}"])
    with tempfile.NamedTemporaryFile(mode="w", dir=directory, delete=False) as output:
        output.write("".join(line + "\n" for line in lines))
    os.replace(output.name, directory / "pi-proxy.env")
