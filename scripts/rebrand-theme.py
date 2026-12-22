#!/usr/bin/env python3
"""Rebrand built upstream frontend themes for QingyuShare.

Usage: rebrand-theme.py <theme-dir> [<theme-dir> ...]

The upstream Vue themes are built at image build time from pinned sources. This
script rewrites user-visible legacy product names and upstream links in the
built assets (JS bundles, HTML entry, manifest and CSS) so the shipped UI uses
the QingyuShare / 清羽分享 branding. Internal storage keys and API paths are
left untouched for compatibility.
"""

import json
import re
import sys
from pathlib import Path

TEXT_SUFFIXES = {".js", ".mjs", ".html", ".htm", ".json", ".css", ".webmanifest"}

REPLACEMENTS = [
    ("文件快递柜 - FileCodeBox", "清羽分享"),
    ("FileCodeBox 管理后台", "清羽分享 管理后台"),
    ("FileCodeBox Admin Console", "QingyuShare Admin Console"),
    ("FileCodeBox - File Transfer", "QingyuShare"),
    ("https://github.com/vastsa/FileCodeBoxFronted", "https://github.com/qingyu-org/Share"),
    ("https://github.com/vastsa/FileCodeBox", "https://github.com/qingyu-org/Share"),
    ("vastsa/FileCodeBoxFronted", "qingyu-org/Share"),
    ("vastsa/FileCodeBox", "qingyu-org/Share"),
    ("FileCodeBox2.2", "QingyuShare"),
    ("FileCodeBox", "QingyuShare"),
    ("文件快递柜", "清羽分享"),
]

MANIFEST_NAME = "清羽分享"
MANIFEST_DESCRIPTION = "清羽分享 · 轻量、安全的文件与文本分享服务"

BANNER_RE = re.compile(r"const\s+\w+\s*=\s*String\.raw`[^`]*____[^`]*`;\s*console\.info\(\w+\);?")


def rebrand_text(text: str) -> str:
    for old, new in REPLACEMENTS:
        text = text.replace(old, new)
    # Drop the upstream ASCII art console banner left in the built bundle.
    text = BANNER_RE.sub("", text)
    return text


def rebrand_manifest(path: Path) -> None:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except Exception:
        return
    if isinstance(data, dict):
        data["name"] = MANIFEST_NAME
        data["short_name"] = MANIFEST_NAME
        if "description" in data:
            data["description"] = MANIFEST_DESCRIPTION
        path.write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")


def rebrand_dir(root: Path) -> int:
    changed = 0
    for path in sorted(root.rglob("*")):
        if not path.is_file() or path.suffix.lower() not in TEXT_SUFFIXES:
            continue
        if path.name == "manifest.json":
            rebrand_manifest(path)
            changed += 1
            continue
        try:
            original = path.read_text(encoding="utf-8")
        except UnicodeDecodeError:
            continue
        updated = rebrand_text(original)
        if updated != original:
            path.write_text(updated, encoding="utf-8")
            changed += 1
    return changed


def main(argv: list[str]) -> int:
    if len(argv) < 2:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    for arg in argv[1:]:
        root = Path(arg)
        if not root.is_dir():
            print(f"rebrand-theme: directory not found: {root}", file=sys.stderr)
            return 1
        count = rebrand_dir(root)
        print(f"rebrand-theme: updated {count} files in {root}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
