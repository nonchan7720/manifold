# shellcheck shell=bash
# Sourced by run.sh and webmcp.sh. Sets BASELINE and GUARDRAILS to the tags of the latest releases of
# manifold and manifold-guardrail, unless they are given, and WORK to a temporary directory that is
# removed on exit.
latest_release() { # tag pattern
  # Prereleases (v1.2.3-dev.*) do not count. Sorting the tags also works in a shallow clone.
  git -C "$ROOT" tag --list "$1" --sort=-version:refname | awk '!/-/ && !found++'
}
BASELINE="${BASELINE:-$(latest_release 'v[0-9]*')}"
GUARDRAILS="${GUARDRAILS:-$(latest_release 'guardrails/v[0-9]*')}"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

extract() { # tag, directory
  mkdir -p "$2"
  git -C "$ROOT" archive "$1" | tar -x -C "$2"
}
