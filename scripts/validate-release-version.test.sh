#!/usr/bin/env bash
set -euo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
validator="$script_dir/validate-release-version.sh"

expect_valid() {
  local version="$1"
  local expected_prerelease="$2"
  local output
  if ! output="$(bash "$validator" "$version")"; then
    printf 'expected valid release version: %s\n' "$version" >&2
    exit 1
  fi
  if [[ "$output" != "$expected_prerelease" ]]; then
    printf 'version %s returned %s, want %s\n' "$version" "$output" "$expected_prerelease" >&2
    exit 1
  fi
}

expect_invalid() {
  local version="$1"
  if bash "$validator" "$version" >/dev/null 2>&1; then
    printf 'expected invalid release version: %s\n' "$version" >&2
    exit 1
  fi
}

expect_valid v0.0.0 prerelease=false
expect_valid v1.2.3 prerelease=false
expect_valid v2.11.0 prerelease=false
expect_valid v1.2.3-beta.1 prerelease=true
expect_valid v1.2.3+build.5 prerelease=false
expect_valid v1.2.3-beta.1+build.5 prerelease=true

expect_invalid v1.2.3.beta
expect_invalid v01.2.3
expect_invalid v1.2.3-01
expect_invalid v1.2
expect_invalid v1.2.3-
expect_invalid 1.2.3
