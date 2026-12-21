#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$repo_root/scripts/check-release-notes.sh"
tmp_dir="$(mktemp -d)"
trap 'rm -rf "$tmp_dir"' EXIT

export RELEASE_NOTES_DIR="$tmp_dir/notes"
mkdir -p "$RELEASE_NOTES_DIR"

expect_failure() {
  if "$@" >/dev/null 2>&1; then
    echo "expected failure: $*" >&2
    exit 1
  fi
}

# No notes for the requested version.
expect_failure bash "$script" v1.2.3

cat > "$RELEASE_NOTES_DIR/v1.2.3.md" <<'EOF'
# Release

## 中文

说明。

## English

Notes.
EOF
bash "$script" v1.2.3

# A bilingual file must still name both sections at heading level two.
sed '/^## English$/d' "$RELEASE_NOTES_DIR/v1.2.3.md" > "$RELEASE_NOTES_DIR/v1.2.4.md"
expect_failure bash "$script" v1.2.4

sed '/^## 中文$/d' "$RELEASE_NOTES_DIR/v1.2.3.md" > "$RELEASE_NOTES_DIR/v1.2.5.md"
expect_failure bash "$script" v1.2.5

printf 'release notes validation tests passed\n'
