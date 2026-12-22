#!/usr/bin/env python3
"""Validate an XDesk release and promote its multi-arch Docker image."""

import argparse
import json
import os
import re
import subprocess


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


def latest_published_tag(pages, tag, prerelease):
    # Include the directly verified release even if the list API has not seen it yet.
    versions = [(semver(tag), tag)]
    for page in pages:
        for release in page:
            if release["draft"] or release["prerelease"] != prerelease:
                continue
            candidate = release["tag_name"]
            version = semver(candidate)
            if version is not None and (not version[3]) == prerelease:
                versions.append((version, candidate))
    return max(versions)[1]


def gh_json(*args):
    return json.loads(subprocess.check_output(["gh", *args], text=True))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    parser.add_argument("--check-draft", action="store_true", help="Validate assets without promoting an image")
    args = parser.parse_args()
    if semver(args.tag) is None:
        parser.error(f"Invalid release tag: {args.tag}")

    repo = os.environ["GITHUB_REPOSITORY"]
    try:
        release = gh_json("release", "view", args.tag, "--repo", repo,
                          "--json", "tagName,isDraft,isPrerelease,assets")
        check_release(release, args.tag, draft=args.check_draft)
        if args.check_draft:
            print(f"Validated complete draft {args.tag}")
            return

        prerelease = release["isPrerelease"]
        channel = "dev" if prerelease else "latest"
        pages = gh_json("api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100")
        newest = latest_published_tag(pages, args.tag, prerelease)
        if newest != args.tag:
            print(f"Skipping {channel} promotion: {newest} is newer than {args.tag}")
            return

        image = f"ghcr.io/{repo.split('/')[0].lower()}/xdesk-server"
        subprocess.run(
            ["docker", "buildx", "imagetools", "create", "--tag", f"{image}:{channel}", f"{image}:{args.tag[1:]}"],
            check=True,
        )
    except (ValueError, KeyError, subprocess.CalledProcessError) as error:
        parser.exit(1, f"::error::{error}\n")


if __name__ == "__main__":
    main()
