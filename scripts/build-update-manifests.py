#!/usr/bin/env python3
"""Build both client update catalogs from published GitHub Releases."""

import argparse
import json
from pathlib import Path
import sys

from release_metadata import ANDROID_MARKER, SORTED_PREFIXES, android_build_marker, check_release, semver


def build_manifests(pages, repo, *, allow_sorted=False):
    published = {}
    for page in pages:
        for release in page:
            tag = release["tag_name"]
            if release["draft"] or semver(tag) is None:
                continue
            uploaded = [asset for asset in release["assets"]
                        if asset["state"] == "uploaded" and asset["size"] > 0]
            if not allow_sorted:
                # Existing clients keep seeing the last release they can install
                # even when they skip the compatibility release.
                if any(asset["name"].startswith(SORTED_PREFIXES) for asset in uploaded):
                    continue
            try:
                check_release({"tagName": tag, "isDraft": False, "isPrerelease": release["prerelease"],
                               "assets": uploaded}, tag, draft=False)
                build_code, marker = android_build_marker(uploaded, tag)
            except ValueError as error:
                print(f"Skipping published release {tag}: {str(error)!r}", file=sys.stderr)
                continue
            # A rebuilt APK can leave several markers for the same build code.
            uploaded = [asset for asset in uploaded
                        if not ANDROID_MARKER.fullmatch(asset["name"]) or asset["name"] == marker]
            base = f"https://github.com/{repo}/releases/"
            if release["html_url"] != f"{base}tag/{tag}" or any(
                not asset["browser_download_url"].startswith(f"{base}download/{tag}/") for asset in uploaded
            ):
                print(f"Skipping published release {tag}: unexpected release or asset URL", file=sys.stderr)
                continue
            keys = ("name", "browser_download_url", "state", "updated_at", "size", "digest")
            assets = [{key: asset[key] for key in keys if key in asset} for asset in uploaded]
            body = release.get("body") or ""
            metadata = {}
            for line in body.partition("\n### 更新内容\n")[0].splitlines():
                if line.startswith("<!-- xdesk-update: ") and line.endswith(" -->"):
                    try:
                        metadata = json.loads(line.removeprefix("<!-- xdesk-update: ").removesuffix(" -->"))
                    except ValueError as error:
                        print(f"Invalid update metadata for {tag}: {str(error)!r}", file=sys.stderr)
                    break
            if "\n### 更新内容\n" in body:
                body = body.split("\n### 更新内容\n", 1)[1]
            notes = body.partition("\n### 快速部署服务端")[0].partition("\n<details>")[0]
            notes = notes.partition("\n**完整变更对比**")[0].strip()
            notes = "\n".join(line for line in notes.splitlines()
                              if not (line.startswith("<!-- xdesk-update: ") and line.endswith(" -->"))).strip()
            published[tag] = {
                "tag_name": tag, "prerelease": release["prerelease"], "html_url": release["html_url"],
                "published_at": release["published_at"], "assets": assets, "android_version_code": build_code,
                "notes": notes[:800],
            }
            if isinstance(metadata, dict) and metadata.get("important") is True:
                published[tag]["important"] = True
                reason = metadata.get("important_reason")
                if isinstance(reason, str) and reason.strip():
                    published[tag]["important_reason"] = reason.strip()[:240]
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
    pages = json.load(sys.stdin)
    legacy = build_manifests(pages, args.repo)
    manifests = build_manifests(pages, args.repo, allow_sorted=True)
    if args.require_tag and not any(release["tag_name"] == args.require_tag for release in manifests["preview"]):
        parser.exit(1, f"Published release {args.require_tag} is missing or incomplete\n")
    args.output.mkdir(parents=True, exist_ok=True)
    for channel, releases in {**legacy, **{f"v2-{k}": v for k, v in manifests.items()}}.items():
        content = json.dumps({"schema": 1, "releases": releases}, separators=(",", ":"))
        (args.output / f"manifest-{channel}.json").write_text(content + "\n", encoding="utf-8")
        print(f"{channel}: {releases[0]['tag_name']} ({len(releases)} releases)")


if __name__ == "__main__":
    main()
