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

# Built admin dashboard chunks embed the upstream frontend package version and
# commit hash. Replace them with the version/commit of this release so the
# footer no longer reports a stale upstream frontend version.
VERSION_CONST_RE = re.compile(
    r'([A-Za-z_$][\w$]*)="([0-9a-fA-F]{7,40})"\.slice\(0,12\),'
    r'([A-Za-z_$][\w$]*)=Object\.freeze\(\{version:"([^"]+)",commit:\1,displayVersion:[^}]+\}\)'
)


def rebrand_text(text: str, version: str | None = None, commit: str | None = None) -> str:
    for old, new in REPLACEMENTS:
        text = text.replace(old, new)
    # Drop the upstream ASCII art console banner left in the built bundle.
    text = BANNER_RE.sub("", text)
    if version:
        def replace_version(match: re.Match[str]) -> str:
            commit_var, old_commit, info_var = match.group(1), match.group(2), match.group(3)
            commit12 = commit if commit and re.fullmatch(r"[0-9a-fA-F]{7,40}", commit) else old_commit
            commit12 = commit12[:12]
            return (
                f'{commit_var}="{commit12}".slice(0,12),'
                f'{info_var}=Object.freeze({{version:"{version}",commit:{commit_var},displayVersion:"{version}"}})'
            )
        text = VERSION_CONST_RE.sub(replace_version, text)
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


def rebrand_dir(root: Path, version: str | None = None, commit: str | None = None) -> int:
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
        updated = rebrand_text(original, version, commit)
        if path.name.lower() in ("index.html", "index.htm") and "</head>" in updated.lower():
            injection = ""
            if "paper-theme.css" not in updated:
                injection += '  <link rel="stylesheet" href="/console/paper-theme.css" />\n'
            if "/console/captcha.js" not in updated:
                injection += '  <script src="/console/captcha.js" defer></script>\n'
            if injection:
                idx = updated.lower().index("</head>")
                updated = updated[:idx] + injection + updated[idx:]
        if updated != original:
            path.write_text(updated, encoding="utf-8")
            changed += 1
    return changed


def main(argv: list[str]) -> int:
    version = None
    commit = None
    dirs: list[str] = []
    i = 1
    while i < len(argv):
        arg = argv[i]
        if arg == "--version" and i + 1 < len(argv):
            version = argv[i + 1].strip().lstrip("vV")
            i += 2
        elif arg == "--commit" and i + 1 < len(argv):
            commit = argv[i + 1].strip()
            i += 2
        else:
            dirs.append(arg)
            i += 1
    if not dirs:
        print(__doc__.strip(), file=sys.stderr)
        return 2
    for arg in dirs:
        root = Path(arg)
        if not root.is_dir():
            print(f"rebrand-theme: directory not found: {root}", file=sys.stderr)
            return 1
        count = rebrand_dir(root, version, commit)
        print(f"rebrand-theme: updated {count} files in {root}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
