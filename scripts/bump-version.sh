#!/usr/bin/env bash
# Single-command version bump across all XDesk packages and scripts.
# Usage: bash scripts/bump-version.sh 0.3.14
set -euo pipefail

VER="${1:-}"
if [[ ! "$VER" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "Usage: bash scripts/bump-version.sh <semver>  (e.g. 0.3.14)" >&2
  exit 1
fi

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

python3 - "$ROOT_DIR" "$VER" <<'PY'
import json, re, sys
from pathlib import Path

root = Path(sys.argv[1])
ver = sys.argv[2]

def sub_file(rel: str, pattern: str, repl: str, count: int = 1):
    p = root / rel
    txt = p.read_text(encoding="utf-8")
    new_txt, n = re.subn(pattern, repl, txt, count=count, flags=re.M)
    if n == 0:
        raise RuntimeError(f"pattern not found in {rel}")
    p.write_text(new_txt, encoding="utf-8")
    print(f"  updated {rel} -> {ver}")

sub_file("web/package.json", r'("version":\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("web/package-lock.json", r'("name":\s*"xdesk-web",\n\s*"version":\s*")[^"]+(")', rf'\g<1>{ver}\2', count=2)
sub_file("client/src-tauri/tauri.conf.json", r'("version":\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("client/src-tauri/Cargo.toml", r'^(version\s*=\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("client/src-tauri/Cargo.lock", r'(name\s*=\s*"xdesk-client"\nversion\s*=\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("server/cmd/xdesk-server/main.go", r'^(var Version\s*=\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("server/internal/hostagent/agent.go", r'^(const Version\s*=\s*")[^"]+(")', rf'\g<1>{ver}\2')
sub_file("scripts/build-macos-app.sh", r"(echo ')[^']+(')", rf"\g<1>{ver}\2")
sub_file("mobile/android/app/build.gradle.kts", r'(versionName\s*=\s*")[^"]+(")', rf'\g<1>{ver}\2')
print(f"==> All 9 version references bumped to {ver}")
PY
