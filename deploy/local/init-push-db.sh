#!/bin/sh
set -eu
# The bootstrap credential is only used by this one-shot job.
case "$PUSH_DB_PASSWORD" in ""|*[!a-f0-9]*) exit 2;; esac
test "${#PUSH_DB_PASSWORD}" -eq 64
psql -X -v ON_ERROR_STOP=1 -h postgres -U bootstrap -d postgres -v push_password="$PUSH_DB_PASSWORD" <<'SQL'
SELECT pg_advisory_lock(734928106310);
SELECT format('CREATE ROLE push LOGIN PASSWORD %L', :'push_password') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'push') \gexec
SELECT 'CREATE DATABASE push OWNER push' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'push') \gexec
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_database d JOIN pg_roles r ON d.datdba = r.oid WHERE d.datname='push' AND r.rolname='push' AND r.rolcanlogin AND NOT r.rolsuper AND NOT r.rolcreatedb AND NOT r.rolcreaterole) THEN
    RAISE EXCEPTION 'push database must be owned by its dedicated login role';
  END IF;
END $$;
REVOKE ALL ON DATABASE push FROM PUBLIC;
SELECT pg_advisory_unlock(734928106310);
SQL
