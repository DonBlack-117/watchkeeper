#!/bin/bash
# Forced command of the deploy key (see docs/deploy.md): the only thing GitHub
# Actions can run on the server. It takes the image tag from the SSH command,
# accepts only this repository's commit tags and restarts the app with it.
set -euo pipefail

image="${SSH_ORIGINAL_COMMAND:-}"
if [[ ! "$image" =~ ^ghcr\.io/donblack-117/watchkeeper:sha-[0-9a-f]{12}$ ]]; then
  echo "refused: not a watchkeeper commit image: ${image:0:100}" >&2
  exit 2
fi

# deploy/roll_test.sh sets WK_ROLL_TEST=1 to point the script at a temporary
# folder and shorten the waits; without it those variables are ignored.
dir=/opt/watchkeeper wait_tries=24 wait_sleep=5
if [[ "${WK_ROLL_TEST:-}" == 1 ]]; then
  dir="${WK_ROLL_DIR:-$dir}" wait_tries="${WK_ROLL_WAIT:-$wait_tries}" wait_sleep="${WK_ROLL_SLEEP:-$wait_sleep}"
fi
cd "$dir"
previous="$(sed -n 's/^WK_IMAGE=//p' .env)"
if [[ ! "$previous" =~ ^[A-Za-z0-9./:_@-]+$ ]]; then
  echo "WK_IMAGE in .env is missing or not an image reference" >&2
  exit 1
fi

use() {
  sed -i "s#^WK_IMAGE=.*#WK_IMAGE=$1#" .env
  docker compose pull app && docker compose up -d --remove-orphans
}

# The image's HEALTHCHECK first runs about 30 s after start.
healthy() {
  local id state
  for _ in $(seq 1 "$wait_tries"); do
    id="$(docker compose ps -q app)"
    state="$(docker inspect --format '{{.State.Health.Status}}' "$id" 2>/dev/null || true)"
    [[ "$state" == healthy ]] && return 0
    sleep "$wait_sleep"
  done
  return 1
}

if ! use "$image" || ! healthy; then
  echo "new image failed to start or is not healthy; rolling back to $previous" >&2
  if ! use "$previous"; then
    echo "ROLLBACK FAILED: .env points to $previous but it is not running" >&2
  fi
  exit 1
fi
docker image prune -f
