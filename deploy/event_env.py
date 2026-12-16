"""Provision independent event service identities without rotating existing secrets."""
import fcntl
import os
from pathlib import Path
import re
import secrets
import stat


EVENT_PASSWORDS = ('EVENT_ADMIN_PASSWORD', 'EVENT_SERVER_PASSWORD', 'EVENT_ROUTER_PASSWORD', 'EVENT_IDENTITY_PASSWORD')


def prepare_event_env(envfile: Path):
    with envfile.open('r+') as out:
        fcntl.flock(out, fcntl.LOCK_EX)
        if stat.S_IMODE(os.fstat(out.fileno()).st_mode) != 0o600:
            raise SystemExit('Event credentials require a private 0600 environment file')
        original = out.read()
        existing = dict(line.split('=', 1) for line in original.splitlines() if '=' in line and not line.startswith('#'))
        values = {k: existing[k] if k in existing else secrets.token_hex(32) for k in EVENT_PASSWORDS}
        if len(set(values.values())) != len(values) or not all(re.fullmatch(r'[A-Za-z0-9._~-]{32,}', v) for v in values.values()):
            raise SystemExit('Use distinct URL-safe event passwords of at least 32 characters')
        additions = ''.join(f'{k}={v}\n' for k, v in values.items() if k not in existing)
        if additions:
            if original and not original.endswith('\n'):
                out.write('\n')
            out.write(additions)
