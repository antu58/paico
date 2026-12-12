#!/usr/bin/env python3
"""Exercise the real event contract and processes in a fresh local Docker project."""
import argparse
import hashlib
import os
from pathlib import Path
import secrets
import socket
import subprocess as sp
import tempfile

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OLD_SHA = '34c40c3db79472b8bb7cfdb14f4a445fd4436cb47d71d9210573349a2235fb79'
OLD_BLOB = '3210c84ab53bcd29297a63d51936bafade0a8681'


def verify(tmp, race):
    project = 'skiff-events-test-' + secrets.token_hex(6)
    env = {**os.environ, 'COMPOSE_PROJECT_NAME': project}
    for k in ['POSTGRES_PASSWORD', 'IDENTITY_DB_PASSWORD', 'SKIFF_DB_PASSWORD', 'REDIS_PASSWORD',
              'EVENT_ADMIN_PASSWORD', 'EVENT_ROUTER_PASSWORD', 'EVENT_SERVER_PASSWORD']:
        env[k] = secrets.token_hex(32)
    env.setdefault('NETWORK_BASE_DIR', str(Path.home()/'Desktop/Project/core/network-base'))
    # Docker reassigns an ephemeral published port on stop/start. Reserve a
    # loopback endpoint for this project so clients reconnect to the same URL.
    with socket.socket() as sock:
        sock.bind(('127.0.0.1', 0))
        env['EVENT_TEST_PORT'] = str(sock.getsockname()[1])
    compose = ['docker', 'compose', '-p', project, '--env-file', os.devnull, '-f', str(HERE/'test-compose.yml')]

    def run(*args, **kw):
        return sp.run(args, cwd=ROOT, env=env, check=True, **kw)

    def output(*args):
        return run(*args, stdout=sp.PIPE).stdout

    def sql(database, data, user='skiff'):
        run(*compose, 'exec', '-T', 'postgres', 'psql', '-Xq', '-v', 'ON_ERROR_STOP=1', '-U', user, '-d', database,
            input=data, stdout=sp.DEVNULL)

    try:
        run(*compose, 'build', 'event-init')
        run(*compose, '-f',str(HERE/'render.yml'), 'run','--rm','--no-deps','event-init')
        run(*compose, 'up', '-d', '--wait', 'postgres', 'redis', 'event-broker')
        run(*compose, 'run', '--rm', '--no-deps', 'event-init')
        run(*compose, 'run', '--rm', '--no-deps', 'event-init')
        current = (ROOT/'server/migrations/001_initial.sql').read_bytes()
        old = output('git', 'cat-file', 'blob', OLD_BLOB)
        assert hashlib.sha256(old).hexdigest() == OLD_SHA
        for name, baseline in [('fresh', current), ('upgraded', old)]:
            sql('postgres', f'CREATE DATABASE {name} OWNER skiff;'.encode(), 'bootstrap')
            sql(name, b'CREATE TABLE schema_migrations(version text PRIMARY KEY, checksum text NOT NULL);\n' + baseline +
                f"\nINSERT INTO schema_migrations VALUES('001_initial.sql','{hashlib.sha256(baseline).hexdigest()}');".encode())
        # Preserve both an unprocessed fact and an old idempotency fence.
        sql('upgraded', b"INSERT INTO users(id,subject) VALUES('u','s'); SELECT skiff_publish_domain_event('m','device.joined','u',now(),'{\"node_id\":\"n\",\"device_type\":\"desktop\"}'); INSERT INTO domain_event_inbox VALUES('u','urn:skiff:core','p');")
        # Each upgrade accepts only its own source and destination checksums.
        # Retry each step before advancing. Even the receipt timestamp and
        # sequence must survive; fix only pg_dump's random psql safety marker.
        dump = [*compose, 'exec', '-T', 'postgres', 'pg_dump', '--restrict-key=SkiffContract', '-U', 'skiff']
        facts = [*dump, '-a', '-t', 'domain_event_*', '-t', 'schema_migrations', '-t', 'items', '-t', 'project_code_counters', '-d', 'upgraded']
        ops = ROOT/'deploy/dev/ops'
        for script in ('event-platform-outbox-inbox.sql', 'session-intent-receipts.sql',
                       'collaboration-expect-reply.sql', 'arch-hardening-p0-p1.psql',
                       'user-cli-auth.psql', 'retire-fuel-and-builtin-pi.psql',
                       'symmetric-file-uploads.psql', 'task-codes-and-planned.psql'):
            if script == 'task-codes-and-planned.psql':
                sql('upgraded', b"INSERT INTO items(user_id,id,title) VALUES ('u','b','second'),('u','a','first');")
            upgrade = (ops/script).read_bytes()
            if script == 'arch-hardening-p0-p1.psql':
                # psql reads stdin here and cannot resolve a host-relative include.
                upgrade = upgrade.replace(b'\\ir arch-hardening-p0-p1.sql', (ops/'arch-hardening-p0-p1.sql').read_bytes())
            sql('upgraded', upgrade)
            first = output(*facts)
            sql('upgraded', upgrade)
            assert first == output(*facts), script
        checksum = output(*compose, 'exec', '-T', 'postgres', 'psql', '-XAt', '-U', 'skiff', '-d', 'upgraded',
                          '-c', "SELECT checksum FROM schema_migrations WHERE version='001_initial.sql'").decode().strip()
        assert checksum == hashlib.sha256(current).hexdigest()
        sql('upgraded', b"DO $$ BEGIN IF NOT EXISTS(SELECT FROM domain_event_outbox WHERE message_id='m' AND published_at IS NULL) OR NOT EXISTS(SELECT FROM domain_event_inbox WHERE message_id='p') THEN RAISE EXCEPTION 'lost legacy rows'; END IF; END $$;")
        sql('upgraded', b"DO $$ BEGIN IF NOT EXISTS(SELECT FROM items WHERE user_id='u' AND id='a' AND code='T-001') OR NOT EXISTS(SELECT FROM project_code_counters WHERE user_id='u' AND prefix='T' AND last_number=2) THEN RAISE EXCEPTION 'task backfill mismatch'; END IF; END $$;")
        dumps = [output(*dump, '-s', '-d', name) for name in ('fresh','upgraded')]
        assert dumps[0] == dumps[1], 'pg_dump schema mismatch'
        print(f'PASS double upgrade vs fresh: {len(dumps[0])} identical bytes, sha256 {hashlib.sha256(dumps[0]).hexdigest()}', flush=True)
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
