#!/usr/bin/env python3
"""Fetch the pinned Windows LGPL archive. Never trust a source for its digest."""

import argparse
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import sys
import tempfile
from urllib.parse import urlsplit
from urllib.request import HTTPRedirectHandler, build_opener

PIN = Path(__file__).resolve().parents[1] / "config/windows-ffmpeg.json"
OFFICIAL = "https://github.com/FFmpeg-Builds/FFmpeg-Builds/releases/download"


def https_url(url):
    parts = urlsplit(url)
    if (parts.scheme != "https" or not parts.hostname or parts.username is not None
            or parts.port == 0 or "#" in url or "\\" in url or not url.isascii()
            or any(ord(c) <= 32 or ord(c) == 127 for c in url)):
        raise ValueError("Expected a credential-free HTTPS URL")
    return url


class DigestMismatch(ValueError):
    pass


class SecureRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        # Release assets redirect to short-lived signed URLs with a query.
        return super().redirect_request(req, fp, code, msg, headers, https_url(newurl))


def read_pin():
    pin = json.loads(PIN.read_text(encoding="utf-8"))
    for name, pattern in (
        ("tag", r"autobuild-[0-9]{4}(?:-[0-9]{2}){4}"),
        ("asset", r"ffmpeg-N-[0-9]+-g[0-9a-f]+-win64-lgpl\.zip"),
        ("sha256", r"[0-9a-f]{64}"),
    ):
        if not isinstance(pin, dict) or not isinstance(pin.get(name), str) or not re.fullmatch(pattern, pin[name]):
            raise ValueError(f"Invalid {name} in config/windows-ffmpeg.json")
    return pin


def fetch(destination, mirror):
    pin = read_pin()
    suffix = f"/{pin['tag']}/{pin['asset']}"
    opener = build_opener(SecureRedirect())
    sources = [("mirror", mirror)] if mirror else []
    sources.append(("upstream", OFFICIAL))
    for source, base in sources:
        try:
            if "?" in base:
                raise ValueError("Mirror must be a base URL")
            url = https_url(base.rstrip("/") + suffix)
            print(f"Downloading {pin['asset']} from {source} ({pin['tag']})", flush=True)
            with tempfile.TemporaryDirectory(dir=destination.parent) as work:
                archive = Path(work) / pin["asset"]
                digest = hashlib.sha256()
                with opener.open(url, timeout=45) as response, archive.open("wb") as out:
                    while chunk := response.read(1 << 20):
                        if out.tell() + len(chunk) > 1 << 30:
                            raise ValueError("Archive too large")
                        digest.update(chunk)
                        out.write(chunk)
                if digest.hexdigest() != pin["sha256"]:
                    raise DigestMismatch()
                archive.replace(destination)
            print(f"Verified {source} archive SHA-256 {pin['sha256']}")
            return
        except (OSError, ValueError, http.client.HTTPException) as error:
            # Avoid logging redirect URLs, query parameters or response bodies.
            reason = "SHA-256 mismatch" if isinstance(error, DigestMismatch) else type(error).__name__
            if source == "upstream":
                raise SystemExit(f"Windows FFmpeg upstream verification failed ({reason}).") from None
            print(f"::warning::Windows FFmpeg mirror failed ({reason}). Trying upstream.", file=sys.stderr)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    fetch(args.destination, os.environ.get("XDESK_WINDOWS_FFMPEG_MIRROR", ""))
