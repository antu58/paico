#!/bin/sh
set -eu
cd "$(dirname "$0")"
python3 render.py --prepare
if [ "$(uname -s)" = Linux ]; then
    export SKIFF_DOCKER_SOCKET_GID="${SKIFF_DOCKER_SOCKET_GID:-$(stat -c %g /var/run/docker.sock)}"
fi
compose() { docker compose -p skiff-local -f docker-compose.yml --env-file .env "$@"; }
. ../events/prepare.sh
prepare_event_broker
. ../build-platform.sh
build_platform skiff-local
compose build skiff-server skiff-web skiff-bot-runtime skiff-user-cloud skiff-cloud-node
python3 render.py --contract
# Explicit project name and compose file; no global cleanup, and never touch
# the existing feishu-orca-bridge or orca-frpc containers/networks/images.
compose up -d --no-build --remove-orphans --wait --wait-timeout 180
# Gateway loads its generated operation contract at startup, not on file change.
compose up -d --no-deps --force-recreate --wait --wait-timeout 60 gateway edge-nginx
compose ps
