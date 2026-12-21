#!/usr/bin/env bash
set -euo pipefail

version="${1:-}"
if [[ -z "$version" ]]; then
  echo "usage: scripts/check-release-notes.sh <version>" >&2
  exit 1
fi

notes_dir="${RELEASE_NOTES_DIR:-release-notes}"
notes_path="$notes_dir/$version.md"

if [[ ! -s "$notes_path" ]]; then
  echo "missing bilingual release notes: $notes_path" >&2
  exit 1
fi
if ! grep -Eq '^##[[:space:]]+中文[[:space:]]*$' "$notes_path"; then
  echo "$notes_path is missing a '## 中文' section" >&2
  exit 1
fi
if ! grep -Eq '^##[[:space:]]+English[[:space:]]*$' "$notes_path"; then
  echo "$notes_path is missing a '## English' section" >&2
  exit 1
fi

printf 'release notes OK: %s\n' "$notes_path"
