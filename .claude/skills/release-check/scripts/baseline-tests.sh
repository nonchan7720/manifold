#!/usr/bin/env bash
# 直前のリリースのテストを、手元のコードに対して実行する。今のテストは変更に合わせて書き換えられて
# いるので、直前のリリースで約束していた動作が変わったことには、元のテストでないと気付けない。
#
#   .claude/skills/release-check/scripts/baseline-tests.sh ./pkg/services/edge ./pkg/config/...
#
# 引数はパッケージ（省略すると ./pkg/... の全部）。BASELINE で版を選べる。
# コンパイルできないパッケージは、関数の引数などが変わったもの。--keep を先頭に付けると作業
# ディレクトリを残すので、呼び出しだけを今のコードに合わせてから、そこで go test を実行する。
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/../../../.." && pwd)"
. "$ROOT/tests/upgrade/baseline.sh"
if [ "${1:-}" = --keep ]; then
  shift
  trap - EXIT
fi

mkdir -p "$WORK/mixed"
# 作業ツリーで消したファイルは、git add する前だと一覧に残っているので除く。
(cd "$ROOT" && git ls-files -z --cached --others --exclude-standard \
  | while IFS= read -r -d '' f; do [ -e "$f" ] || [ -L "$f" ] || continue; printf '%s\0' "$f"; done \
  | tar -c --null --no-recursion -T -) | tar -x -C "$WORK/mixed"
find "$WORK/mixed/pkg" -name '*_test.go' -delete
extract "$BASELINE" "$WORK/baseline"
(cd "$WORK/baseline" && find pkg \( -name '*_test.go' -o -path '*/testdata/*' \) -type f -print0 \
  | tar -c --null -T -) | tar -x -C "$WORK/mixed"

echo "==> the tests of $BASELINE against the working tree ($WORK/mixed)"
[ $# -gt 0 ] || set -- ./pkg/...
cd "$WORK/mixed"
go test -count=1 "$@"
