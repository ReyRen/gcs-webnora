#!/usr/bin/env bash
# Export an already completed RDB. Never run SAVE or change the active AOF.
set -euo pipefail
umask 077
container=gcs-webnora-redis-dev
root=/storage-root-jfs/harness-system/gcs-webnora/redis-snapshots-x86
fail() { echo "Webnora Redis backup: $*" >&2; exit 1; }

state=$(docker inspect -f '{{range .Mounts}}{{if eq .Destination "/data"}}{{.Source}}{{end}}{{end}}' "$container")
[[ "$state" == /* && "$state" != / && -s "$state/dump.rdb" ]] || fail "no local snapshot"
[[ $(findmnt -n -o FSTYPE -T "$state") =~ ^(ext4|xfs)$ ]] || fail "unexpected state filesystem"
[[ "$(stat -c %u:%a "$state")" == 0:700 ]] || fail "unexpected state directory permissions"
[[ "$(realpath -e "$root")" == "$root" && "$(stat -c %u:%a "$root")" == 0:700 ]] || fail "unsafe backup directory"
[[ "$(findmnt -n -o FSTYPE -T "$root" | sort -u)" == fuse.juicefs ]] || fail "JuiceFS not mounted"

# Redis atomically replaces dump.rdb. Opening it once gives a consistent file
# even when the next background save completes during the copy.
tmp=$(mktemp "$state/.rdb-export.XXXXXXXX")
pending=
trap 'rm -f -- "$tmp"; if [[ -n "$pending" ]]; then rm -f -- "$pending"; fi' EXIT
cp -- "$state/dump.rdb" "$tmp"
image=$(docker inspect -f '{{.Image}}' "$container")
docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges:true \
  --mount "type=bind,source=$tmp,target=/data/check.rdb,readonly" \
  --entrypoint redis-check-rdb "$image" /data/check.rdb >/dev/null

# 96 quarter-hour slots. A partial copy must never replace a good backup.
slot=$(date -u +%H%M)
slot=${slot:0:2}$(printf '%02d' "$((10#${slot:2:2} / 15 * 15))")
pending=$(mktemp "$root/.partial.XXXXXXXX")
dd if="$tmp" of="$pending" conv=fsync status=none
cmp -- "$tmp" "$pending"
mv -fT -- "$pending" "$root/$slot.rdb"
pending=
echo "Verified Redis RDB slot $slot UTC"
