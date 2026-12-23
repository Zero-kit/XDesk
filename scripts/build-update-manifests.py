#!/usr/bin/env python3
"""Build both client update catalogs from published GitHub Releases."""

import argparse
import json
from pathlib import Path
import re
import sys

from release_metadata import check_release, semver


def build_manifests(pages, repo):
    published = {}
    for page in pages:
        for release in page:
            tag = release["tag_name"]
            if release["draft"] or semver(tag) is None:
                continue
            uploaded = [asset for asset in release["assets"]
                        if asset["state"] == "uploaded" and asset["size"] > 0]
            try:
                check_release({"tagName": tag, "isDraft": False, "isPrerelease": release["prerelease"],
                               "assets": uploaded}, tag, draft=False)
            except ValueError:
                continue
            base = f"https://github.com/{repo}/releases/"
            if release["html_url"] != f"{base}tag/{tag}" or any(
                not asset["browser_download_url"].startswith(f"{base}download/{tag}/") for asset in uploaded
            ):
                continue
            keys = ("name", "browser_download_url", "state", "updated_at", "size", "digest")
            assets = [{key: asset[key] for key in keys if key in asset} for asset in uploaded]
            marker = re.compile(r"XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt")
            apk = next(asset for asset in assets if asset["name"] == f"XDesk-android-{tag}.apk")
            matching_codes = [int(match[1]) for asset in assets if (match := marker.fullmatch(asset["name"]))
                              and apk.get("digest") == f"sha256:{match[2]}"]
            if not matching_codes:
                continue
            published[tag] = {
                "tag_name": tag, "prerelease": release["prerelease"], "html_url": release["html_url"],
                "published_at": release["published_at"], "assets": assets, "android_version_code": max(matching_codes),
            }
    preview = sorted(published.values(), key=lambda release: semver(release["tag_name"]), reverse=True)
    stable = [release for release in preview if not release["prerelease"]]
    if not stable:
        raise ValueError("No complete stable release is available for the update manifests")
    return {"stable": stable, "preview": preview}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", required=True)
    parser.add_argument("--output", required=True, type=Path)
    parser.add_argument("--require-tag", help="Confirm the release that triggered deployment is in the catalog")
    args = parser.parse_args()
    manifests = build_manifests(json.load(sys.stdin), args.repo)
    if args.require_tag and not any(release["tag_name"] == args.require_tag for release in manifests["preview"]):
        parser.exit(1, f"Published release {args.require_tag} is missing or incomplete\n")
    args.output.mkdir(parents=True, exist_ok=True)
    for channel, releases in manifests.items():
        content = json.dumps({"schema": 1, "releases": releases}, separators=(",", ":"))
        (args.output / f"manifest-{channel}.json").write_text(content + "\n", encoding="utf-8")
        print(f"{channel}: {releases[0]['tag_name']} ({len(releases)} releases)")


if __name__ == "__main__":
    main()
