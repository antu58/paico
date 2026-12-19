"""Rehearse the pre-MCP baseline change only, on a disposable offline PostgreSQL."""
import hashlib
import os
from pathlib import Path
import secrets
import subprocess
import sys

BASELINE = Path('server/migrations/001_initial.sql')
IMAGE = 'postgres:16-alpine'
SEED = """
INSERT INTO users(id,subject) VALUES('u','fixture');
INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES('u','b','Pai','file','avatar.webp');
INSERT INTO bot_memory_events(user_id,bot_id,action) VALUES('u','b','forget');
INSERT INTO bot_sessions(id,user_id,bot_id,memory_seen_seq) VALUES('s','u','b',1);
INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES('u','t','b','s','decision','needs-you');
INSERT INTO session_messages(id,session_id,role,content) VALUES('d','s','assistant','pending');
INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json)
VALUES('u','d','t',1,'s','agent-approval','task','t','opaque','{}');
INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind,upload_digest)
VALUES('a','u','b','s','object','batch','upload','data.txt','text/plain',4,'file',encode(sha256('data'),'hex'));
INSERT INTO user_secrets(user_id,id,handle,name,kind,env_var_name,ciphertext,nonce,wrapped_dek)
VALUES('u','k','fixture','fixture','env','SYNTHETIC','opaque','nonce','wrapped');
INSERT INTO user_secret_grants VALUES('u','k','b');
INSERT INTO session_intent_receipts VALUES('u','b','s','chat','intent','hash','result');
"""
TABLES = ('users', 'bots', 'bot_memory_events', 'bot_sessions', 'items', 'session_messages', 'decisions',
          'session_attachments', 'user_secrets', 'user_secret_grants', 'session_intent_receipts')


def run(*args, data=None):
    return subprocess.run(args, input=data, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          check=True, timeout=60).stdout


def main():
    if os.getenv('PAICO_E2E_ISOLATED') != '1' or os.getenv('DOCKER_HOST') or not run(
            'docker', 'context', 'inspect', '--format', '{{.Endpoints.docker.Host}}').startswith(b'unix://'):
        sys.exit('BLOCKED: confirm local isolated Docker and PAICO_E2E_ISOLATED=1')
    try:
        run('docker', 'image', 'inspect', IMAGE, '--format', '{{.Id}}')
        old = run('git', 'show', '070961b0:' + str(BASELINE))
    except (OSError, subprocess.SubprocessError):
        sys.exit('BLOCKED: requires cached PostgreSQL 16 Alpine and the pre-MCP Git baseline')
    current = BASELINE.read_bytes()
    start = current.index(b'CREATE TABLE mcp_servers (')
    end = current.index(b'CREATE TABLE user_secrets (', start)
    if current[:start] + current[end:] != old:
        sys.exit('BLOCKED: baseline changed outside this rehearsal')
    previous, target = (hashlib.sha256(body).hexdigest() for body in (old, current))
    os.environ['POSTGRES_PASSWORD'] = secrets.token_hex(32)
    container = run('docker', 'run', '--rm', '--pull=never', '-d', '--network=none',
                    '--tmpfs=/var/lib/postgresql/data', '-e', 'POSTGRES_PASSWORD', IMAGE).decode().strip()
    try:
        def pg(*args, data=None):
            return run('docker', 'exec', '-i', '-u', 'postgres', container, *args, data=data)

        def sql(db, code):
            return pg('psql', '-XqAt', '-v', 'ON_ERROR_STOP=1', db, data=code.encode()).strip()

        def snapshot(db):
            rows = [sql(db, f'SELECT row_to_json(x) FROM {table} x') for table in TABLES]
            if any(not row or b'\n' in row for row in rows):
                sys.exit('FAIL: fixture count changed')
            return rows

        pg('sh', '-ec', 'until pg_isready -q -h 127.0.0.1; do sleep 1; done')
        pg('createdb', 'original')
        sql('original', old.decode() + "\nCREATE TABLE schema_migrations(version text PRIMARY KEY,checksum text NOT NULL);"
            f"INSERT INTO schema_migrations VALUES('001_initial.sql','{previous}');" + SEED)
        before = snapshot('original')
        backup = pg('pg_dump', '-Fc', 'original')
        change = current[start:end].decode()
        sql('original', 'BEGIN;' + change + 'ROLLBACK;')
        if sql('original', "SELECT to_regclass('mcp_servers') IS NULL") != b't' or snapshot('original') != before:
            sys.exit('FAIL: incomplete rollback')
        pg('createdb', 'restored')
        pg('pg_restore', '-e', '-d', 'restored', data=backup)
        for db in ('original', 'restored'):
            if snapshot(db) != before or sql(db, 'SELECT checksum FROM schema_migrations') != previous.encode():
                sys.exit('FAIL: changed pre-upgrade state')
            sql(db, 'BEGIN;' + change + f"UPDATE schema_migrations SET checksum='{target}' WHERE checksum='{previous}';COMMIT;")
            if (snapshot(db) != before or sql(db, 'SELECT checksum FROM schema_migrations') != target.encode()
                    or sql(db, 'SELECT count(*) FROM mcp_servers') != b'0'):
                sys.exit('FAIL: upgraded state mismatch')
        print('PASS: rollback, dump/restore and both upgrades; 11 synthetic rows compared per snapshot')
    finally:
        run('docker', 'rm', '-f', container)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError):
        sys.exit('FAIL: check local cached PostgreSQL, Git baseline, fixture and container cleanup')
