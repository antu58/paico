#!/usr/bin/env bash
# Run the complete suite with the service image, unprivileged and offline.
set -euo pipefail
cd "$(dirname "$0")"
tmp=$(mktemp -d)
name="paico-runtime-test-$(basename "$tmp" | tr '[:upper:]' '[:lower:]')"
cleanup() {
  docker rm -f "$name" "$name-cc" >/dev/null 2>&1 || true
  docker rmi "$name:runtime" "$name:builder" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

docker build --target sandbox-build -t "$name:builder" .
docker build -t "$name:runtime" .
docker run --name "$name-cc" --network none --cap-drop ALL --security-opt no-new-privileges -i "$name:builder" \
  cc -static -Wall -Wextra -Werror -O2 -x c - -o /tmp/probe < linux/sandbox-probe.c
docker cp "$name-cc:/tmp/probe" "$tmp/probe"
mounts=(-v "$tmp/probe:/probe:ro" -v "$PWD/linux:/fixtures:ro")
for file in pi-worker.mjs *.test.mjs; do mounts+=(-v "$PWD/$file:/app/$file:ro"); done
docker run --name "$name" --network none --init --pids-limit 256 --read-only --tmpfs /tmp:exec --tmpfs /run/paico-pi:uid=1000,gid=1000,mode=0700,size=512m,noexec,nosuid,nodev \
  --cap-drop ALL --security-opt no-new-privileges "${mounts[@]}" "$name:runtime" \
  sh -c 'cp /probe /tmp/probe && node --test --test-concurrency=1 /fixtures/sandbox-linux.mjs /app/*.test.mjs'
