#!/bin/bash
# Checks that the app container never gets the database superuser's password:
# run with `bash deploy/compose_test.sh` (needs docker compose or podman-compose).
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp "$here/compose.yaml" "$here/Caddyfile" "$here/postgres-init.sh" "$work/"
printf 'WK_DOMAIN=x.sslip.io\nWK_IMAGE=img\nPOSTGRES_PASSWORD=superuser-secret\nWK_DB_PASSWORD=app-secret\nWK_ADMIN_USER=admin\n' >"$work/.env"
cd "$work"
if docker compose version >/dev/null 2>&1; then
  cfg="$(docker compose config)"
else
  cfg="$(podman-compose config 2>/dev/null)"
fi
app="$(printf '%s\n' "$cfg" | awk '/^  app:/{on=1; next} /^  [a-z]/{on=0} on')"
if grep -q superuser-secret <<<"$app"; then
  echo "FAIL: the app service gets POSTGRES_PASSWORD" >&2
  exit 1
fi
grep -q app-secret <<<"$app" || { echo "FAIL: the app service lacks its own password" >&2; exit 1; }
grep -q admin <<<"$app" || { echo "FAIL: WK_ADMIN_USER is not passed to the app" >&2; exit 1; }
echo "compose: the app gets only its own settings"
