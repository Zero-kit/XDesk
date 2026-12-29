#!/usr/bin/env python3
"""Reject a desktop build made while the shared Vite output was being replaced."""
import argparse
import hashlib
from html.parser import HTMLParser
from pathlib import Path


class EntryPoints(HTMLParser):
    def __init__(self):
        super().__init__()
        self.paths = set()

    def handle_starttag(self, tag, attrs):
        if tag not in ("link", "script"):
            return
        for key, value in attrs:
            if key in ("src", "href") and value and value.startswith("/"):
                self.paths.add(value[1:])


def snapshot(dist):
    parser = EntryPoints()
    parser.feed((dist / "index.html").read_text(encoding="utf-8"))
    if not any(path.startswith("assets/") and path.endswith(".js") for path in parser.paths):
        raise SystemExit("Missing production JavaScript entry point. Rebuild web/ first.")
    names = sorted(p.relative_to(dist).as_posix() for p in dist.rglob("*") if p.is_file() and p.name != ".gitkeep")
    missing = parser.paths.difference(names)
    if missing:
        raise SystemExit("Incomplete Web build: " + ", ".join(sorted(missing)))
    stamp = hashlib.sha256()
    for name in names:
        path = dist / name
        stat = path.stat()
        stamp.update(f"{name}\0{stat.st_ino}\0{stat.st_mtime_ns}\0".encode())
        stamp.update(hashlib.sha256(path.read_bytes()).digest())
    return stamp.hexdigest(), names


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--dist", type=Path, default=Path(__file__).resolve().parents[1] / "server/internal/webui/dist")
    parser.add_argument("--client", type=Path)
    parser.add_argument("--expected")
    args = parser.parse_args()
    fingerprint, names = snapshot(args.dist)
    if args.expected and args.expected != fingerprint:
        raise SystemExit("Web build changed during packaging. Finish the Web build and rerun packaging.")
    if not args.client:
        print(fingerprint)
        return
    # Tauri compresses the contents, but its embedded asset keys remain literal.
    # Check all lazy chunks as well as the initial script and stylesheet.
    executable = args.client.read_bytes()
    missing = [name for name in names if name.encode() not in executable]
    if missing:
        raise SystemExit(f"Desktop executable missing {len(missing)} Web asset keys, including {missing[0]}. Rebuild the client.")
    print(f"Verified {len(names)} production Web asset keys in the desktop executable.")


if __name__ == "__main__":
    main()
