#!/usr/bin/env bash
set -euo pipefail

version="${1:-}"
semver_re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-((0|[1-9][0-9]*)|([0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*))(\.((0|[1-9][0-9]*)|([0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)))*)?(\+([0-9A-Za-z-]+)(\.[0-9A-Za-z-]+)*)?$'

if [[ ! "$version" =~ $semver_re ]]; then
  echo "version must match strict SemVer vMAJOR.MINOR.PATCH" >&2
  exit 1
fi

prerelease=false
if [[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+- ]]; then
  prerelease=true
fi
printf 'prerelease=%s\n' "$prerelease"
