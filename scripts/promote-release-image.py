#!/usr/bin/env python3
"""Validate an XDesk release and promote its multi-arch Docker image."""

import argparse
import json
import os
import subprocess
import time


from release_metadata import android_build_code, check_release, semver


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


def wait_for_stable_ci(repo, commit):
    for attempt in range(20):
        result = gh_json(
            "api", "--method", "GET", f"repos/{repo}/actions/workflows/ci.yml/runs",
            "-f", "branch=main", "-f", "event=push", "-f", f"head_sha={commit}", "-F", "per_page=1",
        )
        runs = result["workflow_runs"]
        if runs and runs[0]["status"] == "completed":
            if runs[0]["conclusion"] != "success":
                raise ValueError(f"CI for {commit} finished with {runs[0]['conclusion']}: {runs[0]['html_url']}")
            print(f"Verified main CI for {commit}: {runs[0]['html_url']}")
            return
        if attempt < 19:
            time.sleep(15)
    raise ValueError(f"Timed out waiting for main CI for {commit}")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag")
    modes = parser.add_mutually_exclusive_group()
    modes.add_argument("--check-draft", action="store_true", help="Validate assets without promoting an image")
    modes.add_argument("--publish-draft", action="store_true", help="Validate and publish the release")
    args = parser.parse_args()
    if semver(args.tag) is None:
        parser.error(f"Invalid release tag: {args.tag}")

    repo = os.environ["GITHUB_REPOSITORY"]
    try:
        release = gh_json("release", "view", args.tag, "--repo", repo,
                          "--json", "tagName,isDraft,isPrerelease,assets,databaseId")
        if args.publish_draft or args.check_draft:
            assets = gh_json("api", f"repos/{repo}/releases/{release['databaseId']}/assets?per_page=100")
            build_code = android_build_code(assets, args.tag)
            with open("config/release.json", encoding="utf-8") as config:
                expected_code = json.load(config)["androidVersionCode"]
            if build_code != expected_code:
                raise ValueError(f"Android build marker is {build_code}, expected {expected_code}")
        if args.publish_draft:
            check_release(release, args.tag, draft=release["isDraft"])
            if not release["isDraft"]:
                print(f"Release {args.tag} is already public")
                return
            if not release["isPrerelease"]:
                commit = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
                wait_for_stable_ci(repo, commit)
            prerelease = str(release["isPrerelease"]).lower()
            subprocess.run(
                ["gh", "release", "edit", args.tag, "--repo", repo, "--draft=false", f"--prerelease={prerelease}"],
                check=True,
            )
            return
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
