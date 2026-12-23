"""Shared version and asset rules for publishing XDesk releases."""

import re


NUMBER = r"(?:0|[1-9][0-9]*)"
PRERELEASE_ID = rf"(?:{NUMBER}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
TAG = re.compile(rf"v({NUMBER})\.({NUMBER})\.({NUMBER})(?:-({PRERELEASE_ID}(?:\.{PRERELEASE_ID})*))?")


def semver(tag):
    match = TAG.fullmatch(tag)
    if match is None:
        return None
    major, minor, patch, pre = match.groups()
    identifiers = tuple(
        (False, int(part)) if part.isascii() and part.isdigit() else (True, part)
        for part in pre.split(".")
    ) if pre else ()
    return int(major), int(minor), int(patch), pre is None, identifiers


def check_release(release, tag, draft):
    version = semver(tag)
    if version is None or release["tagName"] != tag:
        raise ValueError(f"Unexpected release tag: {tag}")
    if release["isDraft"] != draft:
        state = "a draft" if draft else "public"
        raise ValueError(f"Release {tag} must be {state}")
    if release["isPrerelease"] != (not version[3]):
        raise ValueError(f"Prerelease flag does not match {tag}")

    names = {
        asset["name"] for asset in release["assets"]
        if asset["state"] == "uploaded" and asset["size"] > 0
    }
    required = {
        "SHA256SUMS.txt", "xdesk-server-linux-amd64", "xdesk-server-linux-arm64",
        "xdesk-server-darwin-arm64", "xdesk-server-windows-amd64.exe",
        "SHA256SUMS-windows.txt", "SHA256SUMS-macos.txt", "SHA256SUMS-linux.txt",
        f"XDesk-android-{tag}.apk",
    }
    missing = sorted(required - names)
    missing.extend(f"*{suffix}" for suffix in ("-setup.exe", ".msi", ".dmg", ".deb", ".AppImage")
                   if not any(name.endswith(suffix) for name in names))
    if not any(re.fullmatch(r"XDesk-android-build-[1-9][0-9]*-[a-f0-9]{64}\.txt", name) for name in names):
        missing.append("Android build and checksum marker")
    if missing:
        raise ValueError(f"Release {tag} is missing uploaded assets: {', '.join(missing)}")


