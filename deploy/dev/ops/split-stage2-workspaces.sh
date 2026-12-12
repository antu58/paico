#!/bin/sh
# Run offline. All three arguments are Docker named volumes.
set -eu
if [ "$#" -ne 3 ] || [ "$1" = "$2" ] || [ "$2" = "$3" ] || [ "$1" = "$3" ]; then
    echo "Usage: $0 OLD_VOLUME EMPTY_BOT_VOLUME EMPTY_WORKER_VOLUME" >&2
    exit 2
fi
for volume in "$@"; do
    case "$volume" in ''|*[!a-zA-Z0-9_.-]*) echo "Invalid volume name" >&2; exit 2;; esac
done
docker volume inspect "$1" >/dev/null
for volume in "$2" "$3"; do docker volume create "$volume" >/dev/null; done
docker run --rm -i --network none --read-only \
    -v "$1:/old:ro" -v "$2:/bots" -v "$3:/workers" \
    --entrypoint sh node:24-bookworm-slim -eu <<'COPY'
for dest in /bots /workers; do
    test -z "$(ls -A "$dest")" || { echo "$dest is not empty" >&2; exit 1; }
    chown 1000:1000 "$dest"
done
for entry in /old/* /old/.[!.]* /old/..?*; do
    [ -e "$entry" ] || [ -L "$entry" ] || continue
    name=${entry##*/}
    if ! printf '%s\n' "$name" | grep -Eq '^[0-9a-f]{32}$'; then
        cp -a -- "$entry" /bots/
        continue
    fi
    test -d "$entry" && test ! -L "$entry"
    install -d -m 700 -o 1000 -g 1000 "/bots/$name" "/workers/$name"
    for part in "$entry"/* "$entry"/.[!.]* "$entry"/..?*; do
        [ -e "$part" ] || [ -L "$part" ] || continue
        case "${part##*/}" in
            workers|router-bot)
                install -d -m 700 -o 1000 -g 1000 "/workers/$name/legacy"
                cp -a -- "$part" "/workers/$name/legacy/";;
            *) cp -a -- "$part" "/bots/$name/";;
        esac
    done
done
COPY
