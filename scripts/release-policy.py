#!/usr/bin/env python3
"""Select the stable release approval path and verify its accepted preview."""

import fnmatch
import json
import os
from pathlib import Path
import re
import runpy
import subprocess

from release_metadata import check_published_baseline, semver, stable_ci_succeeded


SENSITIVE = (
    ".github/workflows/*release*.yml", ".github/workflows/build-*.yml", ".github/workflows/ci.yml",
    ".github/actions/setup-release-python/*", "scripts/requirements-release.txt",
    "scripts/*release*.py", "scripts/upload-release-assets.sh", "scripts/build-update-manifests.py",
    "scripts/fetch-windows-ffmpeg.py", "config/windows-ffmpeg.json",
    "scripts/sync-config.py", "scripts/build-macos-app.sh", "scripts/build-desktop.mjs", "scripts/build-android-aar.sh", "server/Dockerfile",
    "client/src-tauri/tauri.conf.json", "client/src-tauri/*nsis*", "client/src-tauri/*wix*",
    "client/src-tauri/windows/*.wxs", "client/src-tauri/src/*windows*.ps1",
    "client/src-tauri/src/updater*", "web/src/lib/updater.ts", "web/src/lib/semver.ts",
    "web/src/hooks/useRemoteDesktopUpdate.ts", "web/src/lib/secureRelay.ts",
    "web/src/components/auth/ServerConnection.tsx", "web/src/lib/platform.ts", "web/src/lib/prefs.ts",
    "web/src/lib/desktopBuild.ts", "mobile/android/*.gradle.kts", "mobile/android/app/*.gradle.kts",
    "*/data/AppUpdater.kt", "*/data/RemoteUpdateTask.kt", "*/AndroidManifest.xml", "server/internal/store/*",
    "*/data/ServerCertTrust.kt", "*/data/PrefsStore.kt", "*/data/XDeskApi.kt", "*/ui/LoginScreen.kt",
    "*/ui/ServerCertificateDialog.kt", "*/ui/LoginServerPanel.kt", "*/ui/components/DigestCard.kt",
    "*/res/xml/network_security_config.xml", "server/pkg/mobilecore/mobilecore.go",
    "server/cmd/xdesk-host/main.go", "server/cmd/xdesk-viewer/main.go",
    "server/internal/hostagent/winservice/*", "server/internal/hostagent/host_credential.go",
    "server/internal/stream/*", "server/internal/displayprotocol/*", "server/internal/signaling/*",
    "server/internal/endpointkey/*", "server/internal/portforward/*", "server/internal/hostagent/consoleuser/*",
    "server/internal/hostagent/filetransfer/*", "server/internal/hostagent/terminal/*", "server/internal/hostagent/agent_signaling.go",
    "server/internal/hostagent/transport_*.go", "server/internal/viewer/session*.go",
    "server/internal/hostagent/input/*", "server/internal/viewer/clipboard/*",
    "server/pkg/mobilecore/screen_host*.go", "server/pkg/mobilecore/workspace_relay.go",
    "web/src/lib/endpointKey.ts", "web/src/lib/pairing.ts", "web/src/components/devices/Pairing.tsx",
    "web/src/components/devices/Assistance.tsx", "web/src/hooks/useStreamConnection.ts", "web/src/hooks/useHeadlessSession.ts",
    "*/data/EndpointPairing.kt", "*/ui/EndpointPairingDialog.kt", "client/src-tauri/src/pairing.rs",
    "server/internal/hostcredential/*", "server/internal/relaywire/*",
    "server/internal/relay/*", "server/internal/qstream/*", "server/internal/auth/*",
    ".github/workflows/publish-update-manifests.yml", "scripts/smoke-release-image.sh",
    "client/src-tauri/Info.plist", "client/src-tauri/build.rs", "client/src-tauri/capabilities/*",
    "client/src-tauri/permissions/*", "client/src-tauri/src/desktop_access.rs",
    "client/src-tauri/src/desktop_network.rs", "client/src-tauri/src/server_tls.rs",
    "client/src-tauri/src/server_approval.rs", "web/src/components/auth/ServerApproval.tsx",
    "web/src/components/Digest.tsx", "web/src/main.tsx",
    "client/src-tauri/src/config.rs", "client/src-tauri/src/lib.rs", "client/src-tauri/src/host_manager.rs",
    "client/src-tauri/src/viewer_window.rs", "client/src-tauri/src/port_forward.rs",
    "server/cmd/xdesk-server/*", "server/cmd/xdesk-sign-update/*",
    "server/internal/updatesig/*", "server/pkg/mobilecore/update_signature.go",
)
RELEASE_CONFIG = "config/release.json"


def git(*args):
    return subprocess.check_output(["git", *args], text=True)


def gh(*args):
    return json.loads(subprocess.check_output(["gh", *args], text=True))


def changed_files(start, end):
    return git("diff", "--no-renames", "--name-only", "-z", start, end).rstrip("\0").split("\0")


def generated_from(ref, release):
    generator = runpy.run_path(str(Path(__file__).with_name("sync-config.py")))["outputs"]

    def read_at_ref(path):
        return git("show", f"{ref}:{path}")

    return generator(release, json.loads(read_at_ref("config/stream.json")), reader=read_at_ref)


def verify_preview(preview, tag, repo):
    if not re.fullmatch(re.escape(tag) + r"-dev\.[1-9][0-9]*", preview):
        raise ValueError(f"Verified-From must name a {tag}-dev.N tag")
    commit = git("rev-parse", "--verify", f"refs/tags/{preview}^{{commit}}").strip()
    # Published preview tags from before the dev history cleanup still point
    # to their original commits. Accept the matching release tree on dev.
    releases = git("rev-list", "--first-parent", "origin/dev").splitlines()
    if commit not in releases and not any(
        git("rev-parse", f"{head}^{{tree}}").strip() == git("rev-parse", f"{commit}^{{tree}}").strip()
        for head in releases
    ):
        raise ValueError(f"{preview} has no matching release tree on dev")
    published = gh("release", "view", preview, "--repo", repo, "--json", "tagName,isDraft,isPrerelease")
    if published != {"tagName": preview, "isDraft": False, "isPrerelease": True}:
        raise ValueError(f"{preview} must be a public prerelease")

    def read_preview(path):
        return git("show", f"{commit}:{path}")

    previous = json.loads(read_preview(RELEASE_CONFIG))
    current = json.loads(Path(RELEASE_CONFIG).read_text(encoding="utf-8"))
    version_fields = {"version", "androidVersionCode", "important", "importantReason"}
    if (previous["version"] != preview[1:] or current["androidVersionCode"] <= previous["androidVersionCode"]
            or {k: v for k, v in current.items() if k not in version_fields}
            != {k: v for k, v in previous.items() if k not in version_fields}):
        raise ValueError("Only version, increasing Android build code and update importance may change on promotion")

    expected = generated_from(commit, current)
    for path in filter(None, changed_files(commit, "HEAD")):
        if path not in (RELEASE_CONFIG, "config/release-history.json") and (
                path not in expected or Path(path).read_text(encoding="utf-8") != expected[path]):
            raise ValueError(f"{path} differs from the verified preview; publish a new preview first")
        before = git("ls-tree", commit, "--", path).split(maxsplit=1)
        after = git("ls-tree", "HEAD", "--", path).split(maxsplit=1)
        if not before or not after or before[0] != after[0]:
            raise ValueError(f"{path} was added, removed, or changed its file mode")


def requires_approval(tag, repo):
    version = semver(tag)
    if version is None:
        raise ValueError(f"Invalid release tag: {tag}")
    code = json.loads(Path(RELEASE_CONFIG).read_text(encoding="utf-8"))["androidVersionCode"]
    pages = gh("api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100")
    history = check_published_baseline(pages, tag, code)
    if version.prerelease is not None:
        return False

    trailers = git("log", "-1", "--format=%(trailers:only,unfold=true)").splitlines()
    preview = [line.split(":", 1)[1].strip() for line in trailers if line.lower().startswith("verified-from:")]
    hotfix = [line.split(":", 1)[1].strip() for line in trailers if line.lower().startswith("release-hotfix:")]
    if not preview and hotfix == ["true"]:
        return True
    if len(preview) != 1 or not preview[0] or hotfix:
        raise ValueError("Declare exactly one Verified-From trailer, or Release-Hotfix: true for a manual hotfix")
    verify_preview(preview[0], tag, repo)

    previous = [(candidate, name) for candidate, name in history if candidate.prerelease is None and candidate < version]
    if not previous:
        return True
    _, base = max(previous)
    baseline = f"refs/tags/{base}"
    changes = changed_files(baseline, "HEAD")
    tauri = "client/src-tauri/tauri.conf.json"
    if tauri in changes and Path(tauri).exists():
        configs = [json.loads(git("show", f"{ref}:{tauri}")) for ref in (baseline, "HEAD")]
        for config in configs:
            config.pop("version", None)
            config.get("bundle", {}).get("windows", {}).get("wix", {}).pop("version", None)
        if configs[0] == configs[1]:
            changes.remove(tauri)
    return any(fnmatch.fnmatchcase(path, pattern)
               for path in changes for pattern in SENSITIVE)


def check_prepare_ci(tag, repo):
    if (version := semver(tag)) is not None and version.prerelease is None:
        commit = git("rev-parse", "HEAD").strip()
        if not stable_ci_succeeded(repo, commit, gh, require_run=True):
            print(f"Main CI for {commit} is still pending; publication will wait for success")


if __name__ == "__main__":
    try:
        tag, repo = os.environ["GITHUB_REF_NAME"], os.environ["GITHUB_REPOSITORY"]
        check_prepare_ci(tag, repo)
        approval = requires_approval(tag, repo)
        with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as output:
            print(f"requires_approval={str(approval).lower()}", file=output)
    except (ValueError, KeyError, OSError, subprocess.CalledProcessError) as error:
        raise SystemExit(f"::error::{error}")
