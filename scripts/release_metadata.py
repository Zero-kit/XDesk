"""Shared version and asset rules for publishing XDesk releases."""

import re


NUMBER = r"(?:0|[1-9][0-9]*)"
PRERELEASE_ID = rf"(?:{NUMBER}|[0-9A-Za-z-]*[A-Za-z-][0-9A-Za-z-]*)"
TAG = re.compile(rf"v({NUMBER})\.({NUMBER})\.({NUMBER})(?:-({PRERELEASE_ID}(?:\.{PRERELEASE_ID})*))?")
ANDROID_MARKER = re.compile(r"XDesk-android-build-([1-9][0-9]*)-([a-f0-9]{64})\.txt")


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
    latest_stable = max(((version, name) for version, name in history if version[3]), default=None)
    if not candidate[3] and latest_stable and candidate <= latest_stable[0]:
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
    # Historical releases may predate signing. Every new draft must include
    # a nonempty detached signature for each self-update package.
    if draft:
        suffixes = ("-setup.exe", ".msi", ".dmg", ".deb", ".appimage", ".rpm", ".apk")
        required.update(f"{name}.ed25519" for name in names if name.lower().endswith(suffixes))
    missing = sorted(required - names)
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
    apk = next((asset for asset in uploaded if asset["name"] == f"XDesk-android-{tag}.apk"), {})
    matches = [(int(match[1]), asset["name"]) for asset in uploaded
               if (match := ANDROID_MARKER.fullmatch(asset["name"]))
               and apk.get("digest") == f"sha256:{match[2]}"]
    if not matches:
        raise ValueError(f"Release {tag} has no Android build marker matching the uploaded APK SHA-256")
    return max(matches)
