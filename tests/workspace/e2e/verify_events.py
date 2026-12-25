#!/usr/bin/env python3
"""Exercise the real event contract and processes in a fresh local Docker project."""
import argparse
import os
from pathlib import Path
import secrets
import socket
import subprocess as sp
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]


def verify(tmp, race):
    project = 'skiff-events-test-' + secrets.token_hex(6)
    env = {**os.environ, 'COMPOSE_PROJECT_NAME': project}
    for k in ['POSTGRES_PASSWORD', 'IDENTITY_DB_PASSWORD', 'SKIFF_DB_PASSWORD', 'REDIS_PASSWORD',
              'EVENT_ADMIN_PASSWORD', 'EVENT_ROUTER_PASSWORD', 'EVENT_SERVER_PASSWORD', 'EVENT_IDENTITY_PASSWORD']:
        env[k] = secrets.token_hex(32)
    env.setdefault('NETWORK_BASE_DIR', str(ROOT / 'platform'))
    # Docker reassigns an ephemeral published port on stop/start. Reserve a
    # loopback endpoint for this project so clients reconnect to the same URL.
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        env['EVENT_TEST_PORT'] = str(sock.getsockname()[1])
    compose = ['docker', 'compose', '--project-directory', str(ROOT/'deploy/events'), '-p', project, '--env-file', os.devnull, '-f', str(HERE/'test-compose.yml')]

    def run(*args, **kw):
        return sp.run(args, cwd=ROOT, env=env, check=True, **kw)

    def output(*args):
        return run(*args, stdout=sp.PIPE).stdout

    try:
        run(*compose, 'build', 'event-init')
        run(*compose, '-f',str(ROOT/'deploy/events/render.yml'), 'run','--rm','--no-deps','event-init')
        run(*compose, 'up', '-d', '--wait', 'postgres', 'redis', 'event-broker')
        run(*compose, 'run', '--rm', '--no-deps', 'event-init')
        run(*compose, 'run', '--rm', '--no-deps', 'event-init')
        def addr(service, port):
            return output(*compose, 'port', service, str(port)).decode().strip()
        pg = addr('postgres', 5432)
        env.update(SKIFF_TEST_DATABASE_URL=f"postgres://skiff:{env['SKIFF_DB_PASSWORD']}@{pg}/skiff?sslmode=disable",
                   SKIFF_TEST_REDIS_ADDR=addr('redis', 6379), SKIFF_TEST_REDIS_PASSWORD=env['REDIS_PASSWORD'],
                   EVENT_TEST_NATS='nats://'+addr('event-broker',4222), EVENT_TEST_BROKER=output(*compose,'ps','-q','event-broker').decode().strip(),
                   EVENT_TEST_BIN=str(tmp/'skiff-server'))
        flags = ['-race'] if race else []
        run('go','build',*flags,'-o',env['EVENT_TEST_BIN'],'./server')
        sp.run([env['EVENT_TEST_BIN'],'migrate'], cwd=ROOT, env={**env,'DATABASE_URL':env['SKIFF_TEST_DATABASE_URL']}, check=True)
        run('go','test',*flags,'-count=1','-tags=eventplatform','-run','^TestEventPlatformProcesses$','-v','./server')
        if race:
            run('go','test','-count=1','-race','./server/...')
    finally:
        run(*compose,'down','--volumes','--remove-orphans')
        sp.run(['docker','image','rm',project+'-eventctl:local'],stdout=sp.DEVNULL,stderr=sp.DEVNULL)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    parser.add_argument('--race', action='store_true', help='also run all server tests against isolated PG/Redis')
    with tempfile.TemporaryDirectory(prefix='skiff-events-') as d:
        verify(Path(d), parser.parse_args().race)
