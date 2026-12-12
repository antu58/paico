#!/bin/sh
set -eu
cd "$(dirname "$0")"
export SKIFF_SECRETS_DIR="${SKIFF_SECRETS_DIR:-$HOME/services/skiff/secrets}"
export NETWORK_BASE_DIR="${NETWORK_BASE_DIR:-$(dirname "$SKIFF_SECRETS_DIR")/network-base}"
test "$(uname -m)" = x86_64 || { echo "Run natively on the amd64 dev server" >&2; exit 1; }
python3 render.py
# Assemble the identity web build context outside the shared checkout. Do not
# write overlay files, generated Dockerfiles or configs into network-base.
identity_context=$(mktemp -d "${TMPDIR:-/tmp}/skiff-identity-web.XXXXXXXX")
trap 'rm -rf "$identity_context"' EXIT
trap 'exit 1' HUP INT TERM
tar -C "$NETWORK_BASE_DIR" --exclude=node_modules --exclude=dist --exclude=.git -cf "$identity_context/source.tar" web design-system
tar -C "$identity_context" -xf "$identity_context/source.tar"
rm "$identity_context/source.tar"
cp identity-web-nginx.conf "$identity_context/skiff-identity-web-nginx.conf"
cp identity-web.Dockerfile "$identity_context/skiff-identity-web.Dockerfile"
cp -R ../operations-overlay "$identity_context/skiff-operations-overlay"
mkdir -p "$(dirname "$SKIFF_SECRETS_DIR")/cloud-agents/bin" "$(dirname "$SKIFF_SECRETS_DIR")/cloud-agents/home"
mkdir -p "$(dirname "$SKIFF_SECRETS_DIR")/bailian-quota/cli" "$(dirname "$SKIFF_SECRETS_DIR")/bailian-quota/home"
chmod 700 "$(dirname "$SKIFF_SECRETS_DIR")/bailian-quota/home"
compose() (
    # Compose must use the normalized origin written by render.py, not an
    # unnormalized shell value (e.g. a trailing slash in the issuer).
    unset SKIFF_PUBLIC_ORIGIN
    SKIFF_IDENTITY_WEB_CONTEXT="$identity_context" docker compose -p skiff-dev -f docker-compose.yml --env-file "$SKIFF_SECRETS_DIR/.env" "$@"
)
# Serial builds bound peak memory on shared hosts.
. ../events/prepare.sh
prepare_event_broker
compose build skiff-server
compose build skiff-resource
python3 render.py --contract
compose build push-service
compose build release-service
compose build identity-login
compose build skiff-web
compose build skiff-bot-runtime
compose build skiff-cloud-node
# Remove obsolete service containers within skiff-dev only; keep all volumes.
compose up -d --no-build --remove-orphans --wait --wait-timeout 300
# Reload gateway/edge generated configuration after a subsequent deployment.
compose up -d --no-deps --force-recreate --wait gateway release-gateway edge-nginx
compose ps
