#!/bin/sh
set -eu
cd "$(dirname "$0")"
python3 render.py --prepare
compose() { docker compose -p skiff-local -f docker-compose.yml --env-file .env "$@"; }
. ../events/prepare.sh
prepare_event_broker
. ../build-platform.sh
build_platform skiff-local
compose build skiff-server skiff-web
python3 render.py --contract
# Explicit project name and compose file; no global cleanup, and never touch
# the existing feishu-orca-bridge or orca-frpc containers/networks/images.
compose up -d --no-build --remove-orphans --wait --wait-timeout 180
# Gateway loads its generated operation contract at startup, not on file change.
compose up -d --no-deps --force-recreate --wait --wait-timeout 60 gateway edge-nginx
compose ps
