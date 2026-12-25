# shellcheck shell=bash
# Sourced by run.sh, kubernetes.sh and webmcp.sh. Sets BASELINE and GUARDRAILS to the tags of the
# latest releases of manifold and manifold-guardrail, unless they are given, and WORK to a temporary
# directory that is removed on exit.
latest_release() { # tag prefix, package in the manifest
  # The manifest has the version being released in a release pull request, and the latest release of
  # this branch otherwise. Newer tags belong to another series. Prereleases (v1.2.3-dev.*) do not count.
  local limit tag
  limit="$1v$(sed -n "s|^ *\"$2\": *\"\(.*\)\",*$|\1|p" "$ROOT/release-please/manifest.json")"
  for tag in $(git -C "$ROOT" tag --list "$1v[0-9]*" --sort=-version:refname); do
    case "$tag" in *-*) continue ;; esac
    if [ "$(printf '%s\n' "$tag" "$limit" | sort -V | tail -n 1)" = "$limit" ]; then
      echo "$tag"
      return
    fi
  done
  echo "no release tag up to $limit; fetch the tags" >&2
  return 1
}
BASELINE="${BASELINE:-$(latest_release '' .)}"
GUARDRAILS="${GUARDRAILS:-$(latest_release guardrails/ guardrails)}"
[ -n "$BASELINE" ] && [ -n "$GUARDRAILS" ] || exit 1
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

extract() { # tag, directory
  mkdir -p "$2"
  git -C "$ROOT" archive "$1" | tar -x -C "$2"
}
