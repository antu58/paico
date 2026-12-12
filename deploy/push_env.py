"""Persist independent Push service credentials for new and existing deployments."""
import fcntl
import secrets

def prepare_push_env(envfile):
    envfile.chmod(0o600)
    with envfile.open("r+") as output:
        fcntl.flock(output, fcntl.LOCK_EX)
        original = output.read()
        existing = dict(line.split("=", 1) for line in original.splitlines()
                        if "=" in line and not line.startswith("#"))
        missing = [key for key in ("PUSH_DB_PASSWORD", "PUSH_MASTER_KEY", "PUSH_SKIFF_SERVICE_TOKEN")
                   if not existing.get(key)]
        if missing and original and not original.endswith("\n"):
            output.write("\n")
        for key in missing:
            output.write(f"{key}={secrets.token_hex(32)}\n")
