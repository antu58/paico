#!/bin/sh
# Local synthetic fixtures only. No default/shared DSN, downloads or dev login.
set -eu
cd "$(dirname "$0")"
case ${1:-test} in
  preview|test) ;;
  *) echo 'usage: sh server/test-message-resources.sh [test|preview]' >&2; exit 2 ;;
esac
case ${DOCKER_HOST:-$(docker context inspect --format '{{(index .Endpoints "docker").Host}}')} in
  unix://*) ;;
  *) echo 'A local Docker socket is required.' >&2; exit 1 ;;
esac
export GOPROXY=off
container=$(docker run --rm --pull=never -d --label paico.synthetic=message-resources -e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1::5432 postgres:16-alpine)
cleanup() {
  if [ -n "$build" ]; then
    rm -f "$build/server.test" "$build/node-runner.test"
    rmdir "$build"
  fi
  docker stop -t 1 "$container" >/dev/null
}
build=
trap cleanup EXIT
trap 'exit 130' INT TERM
printf 'Temporary PostgreSQL container: %.12s\n' "$container"
for _ in 1 2 3 4 5 6 7 8 9 10; do
  if docker exec "$container" pg_isready -h 127.0.0.1 -U postgres >/dev/null; then break; fi
  sleep 1
done
addr=$(docker port "$container" 5432/tcp)
case $addr in 127.0.0.1:*) ;; *) exit 1 ;; esac
export SKIFF_TEST_DATABASE_URL="postgres://postgres@${addr}/postgres?sslmode=disable"
if [ "${1:-test}" = preview ]; then
  PAICO_RESOURCE_PREVIEW=1 go test -count=1 -v -timeout=8m -run '^TestMessageResourcePreview$'
  exit
fi
# Run the real Linux handlers and device peer inside the isolated container.
# Only the compiled tests and packaged skills enter it, not the worktree.
build=$(mktemp -d "$PWD/.resource-build-XXXXXX")
arch=$(docker image inspect --format '{{.Architecture}}' postgres:16-alpine)
CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go test -c -o "$build/" . ../node-runner
docker cp "$build/." "$container:/tmp/"
git -C .. archive HEAD skills | docker cp - "$container:/tmp/"
docker exec -u postgres -w /tmp -e PAICO_SYNTHETIC_CONTAINER=1 \
  -e SKIFF_TEST_DATABASE_URL='postgres://postgres@127.0.0.1:5432/postgres?sslmode=disable' \
  "$container" /tmp/server.test -test.v -test.timeout=2m -test.run '^TestMessage(ResourceIntegration|MoveUnverified|TransferRecovery|ResourcePolicy)$'
docker exec -u postgres -w /tmp "$container" /tmp/node-runner.test -test.v -test.run '^TestResource(SourceIdentity|CloudPeer)$'
go test -count=1 -v -run '^TestActionBridgeReplay$'
node --test ../runtime/bot-runtime/skiff-mcp.test.mjs
