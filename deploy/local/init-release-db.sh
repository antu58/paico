#!/bin/sh
set -eu
# The bootstrap credential is only used by this one-shot job.
case "$RELEASE_DB_PASSWORD" in ""|*[!a-f0-9]*) exit 2;; esac
test "${#RELEASE_DB_PASSWORD}" -eq 64
psql -X -v ON_ERROR_STOP=1 -h postgres -U bootstrap -d postgres -v release_password="$RELEASE_DB_PASSWORD" <<'SQL'
SELECT pg_advisory_lock(734928106320);
SELECT format('CREATE ROLE release LOGIN PASSWORD %L', :'release_password') WHERE NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'release') \gexec
SELECT 'CREATE DATABASE release OWNER release' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'release') \gexec
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_database d JOIN pg_roles r ON d.datdba = r.oid WHERE d.datname='release' AND r.rolname='release' AND r.rolcanlogin AND NOT r.rolsuper AND NOT r.rolcreatedb AND NOT r.rolcreaterole) THEN
    RAISE EXCEPTION 'release database must be owned by its dedicated login role';
  END IF;
END $$;
REVOKE ALL ON DATABASE release FROM PUBLIC;
SELECT pg_advisory_unlock(734928106320);
SQL
