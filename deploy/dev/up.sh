#!/bin/sh
set -eu
cd "$(dirname "$0")"
export SKIFF_SECRETS_DIR="${SKIFF_SECRETS_DIR:-$HOME/services/skiff/secrets}"
test "$(uname -m)" = x86_64 || { echo "Run natively on the amd64 dev server" >&2; exit 1; }
python3 render.py
compose() (
    # Compose must use the normalized origin written by render.py, not an
    # unnormalized shell value (e.g. a trailing slash in the issuer).
    unset SKIFF_PUBLIC_ORIGIN
    docker compose -p skiff-dev -f docker-compose.yml --env-file "$SKIFF_SECRETS_DIR/.env" "$@"
)
# Serial builds bound peak memory on shared hosts.
. ../events/prepare.sh
prepare_event_broker
compose build skiff-server
python3 render.py --contract
. ../build-platform.sh
build_platform skiff-dev
compose build skiff-web
# Remove obsolete service containers within skiff-dev only; keep all volumes.
compose up -d --no-build --remove-orphans --wait --wait-timeout 300
# Reload gateway/edge generated configuration after a subsequent deployment.
compose up -d --no-deps --force-recreate --wait gateway edge-nginx
python3 ../verify_gateway_contract.py "$(compose ps -q skiff-server)" "$(compose ps -q gateway)"
compose ps
