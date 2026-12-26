#!/usr/bin/env bash
# Runs the WebMCP end-to-end check (.claude/skills/webmcp-e2e) with every pair of browser extension
# and gateway that exists while an existing user upgrades: both new, the extension of the latest
# release with the new gateway, and the new extension with the gateway of the latest release.
#
#   tests/upgrade/webmcp.sh
#
# BASELINE=<tag> chooses the release, and E2E_BROWSER the Chromium to use instead of Playwright's.
# Needs go, git (with tags), node, pnpm, curl and, without a display, xvfb-run. Ports 9999 and 5173
# must be free.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
TMP="$ROOT/tests/upgrade/tmp/webmcp"
SCRIPTS="$ROOT/.claude/skills/webmcp-e2e/scripts"
# A program that is already listening would be tested instead of the one started here.
for url in http://localhost:9999/ http://localhost:5173/; do
  if curl -s -o /dev/null "$url"; then echo "$url is already in use" >&2; exit 1; fi
done

. "$ROOT/tests/upgrade/baseline.sh"

rm -rf "$TMP"
mkdir -p "$TMP"

PIDS=()
cleanup() {
  for pid in "${PIDS[@]:-}"; do [ -n "$pid" ] && kill "$pid" 2>/dev/null || true; done
  # The gateway of the remote mode, when its script did not live to stop it.
  pkill -f "^$TMP/manifold-" || true
  rm -rf "$WORK"
}
trap cleanup EXIT

wait_http() {
  for _ in $(seq 1 150); do
    curl -fsS -o /dev/null "$1" 2>/dev/null && return 0
    sleep 0.2
  done
  echo "timed out waiting for $1" >&2
  return 1
}

echo "==> building manifold and the extension of $BASELINE and the working tree"
extract "$BASELINE" "$WORK/baseline"
for side in baseline current; do
  source="$ROOT"
  [ "$side" = baseline ] && source="$WORK/baseline"
  (cd "$source" && go build -o "$TMP/manifold-$side" .)
  (cd "$source/tools/extension" && pnpm install --frozen-lockfile && pnpm build) \
    >"$TMP/extension-$side.log" 2>&1 || { cat "$TMP/extension-$side.log"; exit 1; }
  cp -r "$source/tools/extension/dist" "$TMP/extension-$side"
done

echo "==> starting the demo page"
(cd "$ROOT/examples/webmcp-demo" && pnpm install --frozen-lockfile) >"$TMP/demo.log" 2>&1
(cd "$SCRIPTS" && pnpm install --frozen-lockfile) >>"$TMP/demo.log" 2>&1
(cd "$ROOT/examples/webmcp-demo" && exec ./node_modules/.bin/vite --strictPort) >>"$TMP/demo.log" 2>&1 &
PIDS+=($!)
wait_http http://localhost:5173/

if [ -z "${E2E_BROWSER:-}" ] && [ -n "${CI:-}" ]; then
  (cd "$SCRIPTS" && pnpm exec playwright install --with-deps chromium)
fi
display=()
[ -z "${DISPLAY:-}" ] && display=(xvfb-run -a)

export ENCRYPT_KEY
ENCRYPT_KEY="$(head -c 32 /dev/urandom | base64)"

failed=()
for pair in current/current baseline/current current/baseline; do
  extension="${pair%/*}" gateway="${pair#*/}"
  name="extension-$extension-gateway-$gateway"
  dir="$TMP/$name"
  mkdir -p "$dir/tmp" # sqlite.path in the configuration
  echo "==> $extension extension, $gateway gateway"

  # v1.32.1 cannot revoke the token on logout (docs/upgrading.md).
  skip_logout=0
  [ "$pair" != current/current ] && [ "$BASELINE" = v1.32.1 ] && skip_logout=1

  # The configuration of the release, which existing users keep when they upgrade.
  cp "$WORK/baseline/examples/webmcp-reverse/config.yaml" "$dir/config.yaml"
  (cd "$dir" && exec "$TMP/manifold-$gateway" gateway --config config.yaml) >"$dir/gateway.log" 2>&1 &
  gateway_pid=$!
  PIDS+=("$gateway_pid")
  wait_http http://localhost:9999/healthz || { tail -20 "$dir/gateway.log"; exit 1; }

  if E2E_EXTENSION="$TMP/extension-$extension" E2E_OUTPUT="$dir" \
    E2E_SKIP_LOGOUT="$skip_logout" "${display[@]}" node "$SCRIPTS/e2e.mjs" >"$dir/e2e.log" 2>&1; then
    echo "    ok"
  else
    failed+=("$name")
    tail -20 "$dir/e2e.log"
  fi
  kill "$gateway_pid"
  wait "$gateway_pid" || true

  # The remote mode, which resolves the user from a JWT. The script starts the gateway itself.
  mkdir -p "$dir/remote/tmp"
  skip_add_pairing=0
  if [ "$extension" = baseline ] && ! grep -rq "Add pairing" "$TMP/extension-baseline"; then
    skip_add_pairing=1
  fi
  cp "$WORK/baseline/.claude/skills/webmcp-e2e/config.remote.e2e.yaml" "$dir/remote/config.yaml"
  if E2E_EXTENSION="$TMP/extension-$extension" E2E_OUTPUT="$dir/remote" \
    E2E_MANIFOLD="$TMP/manifold-$gateway" E2E_MANIFOLD_DIR="$dir/remote" \
    E2E_SKIP_ADD_PAIRING="$skip_add_pairing" \
    "${display[@]}" node "$SCRIPTS/e2e-remote.mjs" >"$dir/remote/e2e.log" 2>&1; then
    echo "    ok (remote mode)"
  else
    failed+=("$name/remote")
    tail -20 "$dir/remote/e2e.log"
  fi
done

if [ ${#failed[@]} -gt 0 ]; then
  echo "failed: ${failed[*]} (logs and screenshots in $TMP)" >&2
  exit 1
fi
