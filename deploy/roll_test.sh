#!/bin/bash
# Tests roll.sh with a fake docker: run with `bash deploy/roll_test.sh`.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
mkdir -p "$work/bin"
cat >"$work/bin/docker" <<'FAKE'
#!/bin/bash
# Fake docker: the app is healthy unless FAKE_HEALTH says otherwise.
echo "$*" >>"$FAKE_LOG"
case "$*" in
  "compose ps -q app") echo abc123 ;;
  inspect*) echo "${FAKE_HEALTH:-healthy}" ;;
  "compose pull app") [[ -n "${FAKE_PULL_FAIL:-}" ]] && grep -q bbbb .env && exit 1 ;;
esac
exit 0
FAKE
chmod +x "$work/bin/docker"
export PATH="$work/bin:$PATH" WK_ROLL_TEST=1 WK_ROLL_DIR="$work" WK_ROLL_WAIT=2 WK_ROLL_SLEEP=0 FAKE_LOG="$work/log"
old=ghcr.io/donblack-117/watchkeeper:sha-aaaaaaaaaaaa
new=ghcr.io/donblack-117/watchkeeper:sha-bbbbbbbbbbbb
fail() { echo "FAIL: $*" >&2; exit 1; }

# Given a healthy new image, when it is rolled out, then .env keeps it.
echo "WK_IMAGE=$old" >"$work/.env"
SSH_ORIGINAL_COMMAND=$new bash "$here/roll.sh" >/dev/null || fail "healthy roll exited non-zero"
grep -qx "WK_IMAGE=$new" "$work/.env" || fail "healthy image not kept"

# Given a new image that never gets healthy, when it is rolled out, then the
# previous image is restored and the script fails.
echo "WK_IMAGE=$old" >"$work/.env"
if FAKE_HEALTH=unhealthy SSH_ORIGINAL_COMMAND=$new bash "$here/roll.sh" >/dev/null 2>&1; then
  fail "unhealthy roll must exit non-zero"
fi
grep -qx "WK_IMAGE=$old" "$work/.env" || fail "previous image not restored"

# Given the new image cannot be pulled, then the previous one is restored.
echo "WK_IMAGE=$old" >"$work/.env"
if FAKE_PULL_FAIL=1 SSH_ORIGINAL_COMMAND=$new bash "$here/roll.sh" >/dev/null 2>&1; then
  fail "failed pull must exit non-zero"
fi
grep -qx "WK_IMAGE=$old" "$work/.env" || fail "previous image not restored after a failed pull"

# Given the test switches are set without WK_ROLL_TEST, then they are ignored.
echo "WK_IMAGE=$old" >"$work/.env"
WK_ROLL_TEST= SSH_ORIGINAL_COMMAND=$new bash "$here/roll.sh" >/dev/null 2>&1 || true
grep -qx "WK_IMAGE=$old" "$work/.env" || fail "WK_ROLL_DIR honoured without WK_ROLL_TEST"

# Given a tag from somewhere else, then it is refused before touching .env.
SSH_ORIGINAL_COMMAND="evil.io/x:latest" bash "$here/roll.sh" 2>/dev/null && fail "foreign image accepted"
grep -qx "WK_IMAGE=$old" "$work/.env" || fail ".env changed by a refused tag"
echo "roll.sh: all scenarios pass"
