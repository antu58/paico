#!/bin/sh
set -eu
cd "$(dirname "$0")"
python3 render.py
if [ "$(uname -s)" = Linux ]; then
    export SKIFF_DOCKER_SOCKET_GID="${SKIFF_DOCKER_SOCKET_GID:-$(stat -c %g /var/run/docker.sock)}"
fi
# Build a separate copy of network-base/web, never write to its checkout.
NETWORK_BASE_DIR=${NETWORK_BASE_DIR:-$(sed -n 's/^NETWORK_BASE_DIR=//p' .env)}
export NETWORK_BASE_DIR
test -f "$NETWORK_BASE_DIR/event-platform/tools/go.mod" || { echo 'Missing event-platform/tools checkout' >&2; exit 1; }
identity_context=$(mktemp -d "${TMPDIR:-/tmp}/skiff-local-identity-web.XXXXXXXX")
trap 'rm -rf "$identity_context"' EXIT
trap 'exit 1' HUP INT TERM
tar -C "$NETWORK_BASE_DIR" --exclude=node_modules --exclude=dist --exclude=.git -cf "$identity_context/source.tar" web design-system
tar -C "$identity_context" -xf "$identity_context/source.tar"
rm "$identity_context/source.tar"
cp ../dev/identity-web-nginx.conf "$identity_context/skiff-identity-web-nginx.conf"
cp ../dev/identity-web.Dockerfile "$identity_context/skiff-identity-web.Dockerfile"
cp -R ../operations-overlay "$identity_context/skiff-operations-overlay"
export SKIFF_IDENTITY_WEB_CONTEXT="$identity_context"
compose() { docker compose -p skiff-local -f docker-compose.yml --env-file .env "$@"; }
. ../events/prepare.sh
prepare_event_broker
compose build skiff-user-cloud
# Explicit project name and compose file; no global cleanup, and never touch
# the existing feishu-orca-bridge or orca-frpc containers/networks/images.
docker compose -p skiff-local -f docker-compose.yml --env-file .env up -d --build --remove-orphans --wait --wait-timeout 180
# Gateway loads its generated operation contract at startup, not on file change.
docker compose -p skiff-local -f docker-compose.yml --env-file .env up -d --no-deps --force-recreate --wait --wait-timeout 60 gateway release-gateway edge-nginx
docker compose -p skiff-local -f docker-compose.yml --env-file .env ps
