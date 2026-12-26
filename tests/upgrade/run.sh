#!/usr/bin/env bash
# Runs the gateway of the latest release and the one built from the working tree side by side, and
# fails when an existing user would notice a difference that is not listed in known_changes_test.go.
#
#   tests/upgrade/run.sh                    # against the latest release tag of this branch
#   BASELINE=v1.32.1 tests/upgrade/run.sh   # against a given release
#
# Arguments are passed to `go test` (e.g. -run TestStoredData -v). Needs go and git (with tags). The
# tests that use an emulated service also need docker; without it they are skipped, except in CI.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
TMP="$ROOT/tests/upgrade/tmp"
. "$ROOT/tests/upgrade/baseline.sh"

mkdir -p "$TMP"
echo "==> building manifold $BASELINE, manifold-guardrail $GUARDRAILS and the working tree"
extract "$BASELINE" "$WORK/baseline"
extract "$GUARDRAILS" "$WORK/guardrails"
(cd "$WORK/baseline" && go build -o "$TMP/manifold-baseline" .)
(cd "$WORK/guardrails/guardrails" && go build -o "$TMP/manifold-guardrail" .)
(cd "$ROOT" && go build -o "$TMP/manifold-current" .)
(cd "$ROOT/guardrails" && go build -o "$TMP/manifold-guardrail-current" .)

echo "==> comparing them"
export MANIFOLD_BASELINE_BIN="$TMP/manifold-baseline"
export MANIFOLD_BIN="$TMP/manifold-current"
export MANIFOLD_GUARDRAIL_BIN="$TMP/manifold-guardrail"
export MANIFOLD_GUARDRAIL_CURRENT_BIN="$TMP/manifold-guardrail-current"
export MANIFOLD_BASELINE_VERSION="$BASELINE"
cd "$ROOT"
go test -count=1 -timeout 10m "$@" ./tests/upgrade
