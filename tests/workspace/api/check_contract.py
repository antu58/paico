"""Public Compose contracts only: no credentials, containers or server required."""
import json
import os
from pathlib import Path
import subprocess


def check():
    deploy = Path(__file__).resolve().parents[3] / "deploy"
    for name in ('local', 'dev'):
        args = ['docker', 'compose', '--env-file', os.devnull, '-p', 'skiff-contract',
                '-f', str(deploy/name/'docker-compose.yml'), 'config', '--format', 'json',
                '--no-interpolate', '--no-env-resolution']
        services = json.loads(subprocess.check_output(args))['services']
        broker = services['event-broker']
        init = services['event-init']
        core = services['skiff-server']
        assert broker['image'] == 'nats:2.12.12-alpine' and not broker.get('ports')
        assert any(v['source'] == 'event-data' and v['target'] == '/data' for v in broker['volumes'])
        assert init['depends_on']['event-broker']['condition'] == 'service_healthy'
        assert init['command'] == ['apply', '--manifest', '/manifest.json']
        assert set(init['environment']) == {'NATS_ADMIN_URL'}
        assert core['depends_on']['event-init']['condition'] == 'service_completed_successfully'
        identity = services['identity-provider']['environment']
        assert identity['IDENTITY_USER_EVENTS_SUBJECT'] == 'skiff.events.identity.lifecycle'
        assert identity['IDENTITY_EVENT_BUS_INBOX_PREFIX'] == '_INBOX.skiff-identity'
        assert 'EVENT_IDENTITY_PASSWORD' in identity['IDENTITY_EVENT_BUS_URL']
        env = core['environment']
        assert env['EVENT_NATS_USER'] == 'skiff-server' and env['EVENT_ROUTER_NATS_USER'] == 'skiff-event-router'
        assert env['EVENT_NATS_PASSWORD'] != env['EVENT_ROUTER_NATS_PASSWORD']
        assert all('EVENT_ADMIN_PASSWORD' not in str(v) for v in env.values())
        assert 'skiff-event-router' not in services
        assert not any(key.startswith('EVENT_') for key in services['skiff-notification']['environment'])
        print(f'PASS {name}: internal broker, eventctl dependency, distinct Core identities, independent SSE')
