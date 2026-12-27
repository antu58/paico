"""Rehearse the device-secret baseline change only, on a disposable offline PostgreSQL."""
import hashlib
import os
import secrets
import subprocess
import sys

# Pin both sides of this historical change. New schema edits belong to their own rehearsal.
BEFORE = 'f470c577da70112c433b21351f3c0d813baf1b13'
AFTER = '4a3fe01eaba555b09704282dee62e87da7af377c'
IMAGE = 'postgres:16-alpine'
SEED = """
INSERT INTO users(id,subject) VALUES('u','fixture');
INSERT INTO agent_nodes(user_id,id,owner_subject,name) VALUES('u','desk','fixture','device');
INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename,host_node_id) VALUES('u','b','Pai','file','avatar.webp','desk');
INSERT INTO bot_sessions(id,user_id,bot_id) VALUES('s','u','b');
INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES('u','t','b','s','decision','needs-you');
INSERT INTO session_messages(id,session_id,role,content) VALUES('d','s','assistant','pending');
INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json)
VALUES('u','d','t',1,'s','agent-approval','task','t','opaque','{}');
INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind,upload_digest)
VALUES('a','u','b','s','object','batch','upload','data.txt','text/plain',4,'file',encode(sha256('data'),'hex'));
INSERT INTO mcp_servers(user_id,id,name,url,header_names,ciphertext,nonce,wrapped_dek)
VALUES('u','mcp_'||repeat('1',32),'fixture','https://example.invalid','["Authorization"]','opaque','nonce','wrapped');
INSERT INTO user_secrets(user_id,id,handle,name,kind,env_var_name,ciphertext,nonce,wrapped_dek)
VALUES('u','k','fixture','fixture','env','SYNTHETIC','opaque','nonce','wrapped');
INSERT INTO user_secret_grants VALUES('u','k','b');
INSERT INTO session_intent_receipts VALUES('u','b','s','chat','intent','hash','result');
"""
TABLES = ('users', 'bots', 'agent_nodes', 'bot_sessions', 'items', 'session_messages', 'decisions',
          'session_attachments', 'mcp_servers', 'session_intent_receipts')
REMOVED = ('user_secrets', 'user_secret_grants')


def run(*args, data=None):
    return subprocess.run(args, input=data, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                          check=True, timeout=60).stdout


def main():
    if os.getenv('PAICO_E2E_ISOLATED') != '1' or os.getenv('DOCKER_HOST') or not run(
            'docker', 'context', 'inspect', '--format', '{{.Endpoints.docker.Host}}').startswith(b'unix://'):
        sys.exit('BLOCKED: confirm local isolated Docker and PAICO_E2E_ISOLATED=1')
    try:
        run('docker', 'image', 'inspect', IMAGE, '--format', '{{.Id}}')
        old = run('git', 'cat-file', 'blob', BEFORE)
        current = run('git', 'cat-file', 'blob', AFTER)
    except (OSError, subprocess.SubprocessError):
        sys.exit('BLOCKED: requires cached PostgreSQL 16 Alpine and both device-secret Git snapshots')
    start = old.index(b'CREATE TABLE user_secrets (')
    end = old.index(b'-- The first winning terminal transition', start)
    if old[:start] + old[end:] != current:
        sys.exit('FAIL: historical snapshots differ outside the two retired tables')
    previous, target = (hashlib.sha256(body).hexdigest() for body in (old, current))
    os.environ['POSTGRES_PASSWORD'] = secrets.token_hex(32)
    container = run('docker', 'run', '--rm', '--pull=never', '-d', '--network=none',
                    '--tmpfs=/var/lib/postgresql/data', '-e', 'POSTGRES_PASSWORD', IMAGE).decode().strip()
    try:
        def pg(*args, data=None):
            return run('docker', 'exec', '-i', '-u', 'postgres', container, *args, data=data)

        def sql(db, code):
            return pg('psql', '-XqAt', '-v', 'ON_ERROR_STOP=1', db, data=code.encode()).strip()

        def snapshot(db, tables=TABLES):
            rows = [sql(db, f'SELECT row_to_json(x) FROM {table} x') for table in tables]
            if any(not row or b'\n' in row for row in rows):
                sys.exit('FAIL: fixture count changed')
            return rows

        pg('sh', '-ec', 'until pg_isready -q -h 127.0.0.1; do sleep 1; done')
        pg('createdb', 'original')
        sql('original', old.decode() + "\nCREATE TABLE schema_migrations(version text PRIMARY KEY,checksum text NOT NULL);"
            f"INSERT INTO schema_migrations VALUES('001_initial.sql','{previous}');" + SEED)
        before = snapshot('original')
        legacy = snapshot('original', REMOVED)
        backup = pg('pg_dump', '-Fc', 'original')
        change = "DROP TABLE user_secret_grants; DROP TABLE user_secrets;"
        sql('original', 'BEGIN;' + change + 'ROLLBACK;')
        if snapshot('original', REMOVED) != legacy or snapshot('original') != before:
            sys.exit('FAIL: incomplete rollback')
        pg('createdb', 'restored')
        pg('pg_restore', '-e', '-d', 'restored', data=backup)
        for db in ('original', 'restored'):
            if (snapshot(db) != before or snapshot(db, REMOVED) != legacy
                    or sql(db, 'SELECT checksum FROM schema_migrations') != previous.encode()):
                sys.exit('FAIL: changed pre-upgrade state')
            sql(db, 'BEGIN;' + change + f"UPDATE schema_migrations SET checksum='{target}' WHERE checksum='{previous}';COMMIT;")
            if (snapshot(db) != before or sql(db, 'SELECT checksum FROM schema_migrations') != target.encode()
                    or any(sql(db, f"SELECT to_regclass('{table}') IS NULL") != b't' for table in REMOVED)):
                sys.exit('FAIL: upgraded state mismatch')
        print('PASS: rollback, dump/restore and both upgrades; 10 rows preserved including MCP, two legacy tables retired')
    finally:
        run('docker', 'rm', '-f', container)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, subprocess.SubprocessError):
        sys.exit('FAIL: check local cached PostgreSQL, Git baseline, fixture and container cleanup')
