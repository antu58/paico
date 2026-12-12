#!/bin/sh
set -eu
# Use the isolated push account after push-service has applied its migrations.
# The service token is used by Skiff; an optional app key can be rotated in
# the console. Existing application settings and credentials are preserved.
psql -X -v ON_ERROR_STOP=1 -h postgres -U push -d push -c "INSERT INTO push_apps(app_id,name) VALUES('skiff','派派协作 · PaiCo') ON CONFLICT(app_id) DO UPDATE SET name=EXCLUDED.name"
