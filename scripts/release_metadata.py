"""Shared version and asset rules for publishing XDesk releases."""

from __future__ import annotations

import re

from semver import Version

ANDROID_MARKER = re.compile(r"(?:90-)?XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt")
SORTED_PREFIXES = ("01-", "02-", "03-", "04-", "10-", "90-", "91-")


def semver(tag: str) -> Version | None:
    if not tag.startswith("v") or "+" in tag or tag != tag.strip():
        return None
    try:
        return Version.parse(tag[1:])
    except ValueError:
        return None


def check_published_baseline(pages, tag, build_code):
    """Return the published version history after checking both upgrade channels."""
    candidate = semver(tag)
    history = []
    for page in pages:
        for release in page:
            published_tag = release["tag_name"]
            version = semver(published_tag)
            if release["draft"] or version is None or published_tag == tag:
                continue
            history.append((version, published_tag))
            assets = release["assets"]
            # Older releases predate the Android build marker.
            if any(ANDROID_MARKER.fullmatch(asset["name"]) for asset in assets):
                previous_code = android_build_code(assets, published_tag)
                if previous_code >= build_code:
                    raise ValueError(
                        f"Android build code {build_code} must exceed published build "
                        f"{previous_code} ({published_tag})"
                    )
    latest_stable = max(((version, name) for version, name in history if version.prerelease is None), default=None)
    if candidate.prerelease is not None and latest_stable and candidate <= latest_stable[0]:
        raise ValueError(f"Preview {tag} must be newer than published stable release {latest_stable[1]}")
    return history


def stable_ci_succeeded(repo, commit, gh, *, require_run=False):
    result = gh(
        "api", "--method", "GET", f"repos/{repo}/actions/workflows/ci.yml/runs",
        "-f", "branch=main", "-f", "event=push", "-f", f"head_sha={commit}", "-F", "per_page=1",
    )
    runs = result["workflow_runs"]
    if not runs and require_run:
        raise ValueError(f"No main push CI run found for {commit}; retry after CI starts")
    if not runs or runs[0]["status"] != "completed":
        return False
    run = runs[0]
    if run["conclusion"] != "success":
        raise ValueError(f"CI for {commit} finished with {run['conclusion']}: {run['html_url']}")
    print(f"Verified main CI for {commit}: {run['html_url']}")
    return True


def check_release(release, tag, draft):
    version = semver(tag)
    if version is None or release["tagName"] != tag:
        raise ValueError(f"Unexpected release tag: {tag}")
    if release["isDraft"] != draft:
        state = "a draft" if draft else "public"
        raise ValueError(f"Release {tag} must be {state}")
    if release["isPrerelease"] != (version.prerelease is not None):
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
    def published_name(name):
        prefix = "90-" if name.startswith("SHA256SUMS") else "10-" if name.startswith("xdesk-server-") else "04-"
        return name in names or prefix + name in names

    missing = sorted(name for name in required if not published_name(name))
    # Historical releases may predate signing. Sorted installers are always
    # signed, including when validating an already public Release.
    suffixes = ("-setup.exe", ".msi", ".dmg", ".deb", ".appimage", ".rpm", ".apk")
    for name in sorted(names):
        if not name.lower().endswith(suffixes):
            continue
        sorted_installer = name.startswith(SORTED_PREFIXES[:4])
        sidecar = ("91-" if sorted_installer else "") + name + ".ed25519"
        if (draft or sorted_installer) and sidecar not in names:
            missing.append(sidecar)
    missing.extend(f"*{suffix}" for suffix in ("-setup.exe", ".msi", ".dmg", ".deb", ".AppImage")
                   if not any(name.endswith(suffix) for name in names))
    if not any(ANDROID_MARKER.fullmatch(name) for name in names):
        missing.append("Android build and checksum marker")
    if missing:
        raise ValueError(f"Release {tag} is missing uploaded assets: {', '.join(missing)}")


def android_build_code(assets, tag):
    return android_build_marker(assets, tag)[0]


def android_build_marker(assets, tag):
    uploaded = [asset for asset in assets if asset["state"] == "uploaded" and asset["size"] > 0]
    legacy = f"XDesk-android-{tag}.apk"
    apks = [asset for asset in uploaded if asset["name"] in (legacy, "04-" + legacy)]
    if len(apks) != 1:
        raise ValueError(f"Release {tag} must provide exactly one Android APK")
    apk = apks[0]
    matches = [(int(match[1]), asset["name"]) for asset in uploaded
               if (match := ANDROID_MARKER.fullmatch(asset["name"]))
               and apk.get("digest") == f"sha256:{match[2]}"]
    if not matches:
        raise ValueError(f"Release {tag} has no Android build marker matching the uploaded APK SHA-256")
    return max(matches)
