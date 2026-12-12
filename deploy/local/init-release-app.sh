#!/bin/sh
set -eu
# Preserve existing app settings when deploying again.
psql -X -v ON_ERROR_STOP=1 -h postgres -U release -d release -c "INSERT INTO release_apps(app_id,name,default_channel,public_enabled) VALUES('skiff','派派协作（PaiCo）','stable',true) ON CONFLICT(app_id) DO NOTHING"
