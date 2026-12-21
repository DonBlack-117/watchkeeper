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

# WK_ROLL_DIR and WK_ROLL_WAIT exist for deploy/roll_test.sh; sshd passes no
# environment to the forced command, so the deploy key cannot set them.
cd "${WK_ROLL_DIR:-/opt/watchkeeper}"
previous="$(sed -n 's/^WK_IMAGE=//p' .env)"
if [[ -z "$previous" ]]; then
  echo "WK_IMAGE is missing from .env" >&2
  exit 1
fi

use() {
  sed -i "s#^WK_IMAGE=.*#WK_IMAGE=$1#" .env
  docker compose pull app
  docker compose up -d --remove-orphans
}

# The image's HEALTHCHECK first runs about 30 s after start.
healthy() {
  local id state
  for _ in $(seq 1 "${WK_ROLL_WAIT:-24}"); do
    id="$(docker compose ps -q app)"
    state="$(docker inspect --format '{{.State.Health.Status}}' "$id" 2>/dev/null || true)"
    [[ "$state" == healthy ]] && return 0
    sleep "${WK_ROLL_SLEEP:-5}"
  done
  return 1
}

use "$image"
if ! healthy; then
  echo "new image is not healthy; rolling back to $previous" >&2
  use "$previous"
  exit 1
fi
docker image prune -f
