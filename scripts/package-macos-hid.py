#!/usr/bin/env python3
"""Create a separate Developer ID build of XDesk with an authorized virtual HID host."""

import argparse
import datetime as dt
import hashlib
import plistlib
import re
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HID = "com.apple.developer.hid.virtual.device"
TEAM = "com.apple.developer.team-identifier"
APP_ID = "com.apple.application-identifier"
SECURITY = "/usr/bin/security"
CODESIGN = "/usr/bin/codesign"


def run(*args, timeout=120):
    return subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          timeout=timeout, check=True).stdout


def profile_settings(profile, identity, host_id):
    """Return only the host's three entitlements and matching certificate fingerprints."""
    match = re.fullmatch(r"Developer ID Application: [^\r\n]+ \(([A-Z0-9]{10})\)", identity)
    if not match:
        raise ValueError("Supply the full Developer ID Application identity including its team")
    team = match.group(1)
    if not re.fullmatch(r"[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+", host_id):
        raise ValueError("Expected an explicit helper bundle ID")
    if (profile.get("ProvisionsAllDevices") is not True or "ProvisionedDevices" in profile
            or not isinstance(profile.get("Platform"), list)
            or not {"OSX", "macOS"}.intersection(profile["Platform"])):
        raise ValueError("Expected a macOS Developer ID distribution profile")
    created, expires = profile.get("CreationDate"), profile.get("ExpirationDate")
    now = dt.datetime.now(dt.timezone.utc).replace(tzinfo=None)  # plistlib returns naive UTC
    if not (isinstance(created, dt.datetime) and isinstance(expires, dt.datetime)
            and created <= now < expires):
        raise ValueError("Provisioning profile is expired or not yet valid")
    grants = profile.get("Entitlements", {})
    if profile.get("TeamIdentifier") != [team] or grants.get(TEAM) != team:
        raise ValueError("Profile team does not match the signing identity")
    # Older Apple accounts can have an App ID prefix distinct from their team ID.
    prefixes = profile.get("ApplicationIdentifierPrefix", [])
    if not (isinstance(prefixes, list) and len(prefixes) == 1
            and re.fullmatch(r"[A-Z0-9]{10}", prefixes[0])):
        raise ValueError("Expected a single App ID prefix")
    app_id = f"{prefixes[0]}.{host_id}"
    if grants.get(APP_ID) != app_id or grants.get("application-identifier", app_id) != app_id:
        raise ValueError("The profile must authorize the exact helper bundle ID")
    if grants.get(HID) is not True or grants.get("get-task-allow") or grants.get("com.apple.security.get-task-allow"):
        raise ValueError(f"Release authorization for {HID} is required")
    # security find-identity and codesign use SHA-1 as a keychain selector only.
    fingerprints = {hashlib.sha1(cert).hexdigest().upper()
                    for cert in profile.get("DeveloperCertificates", []) if isinstance(cert, bytes) and cert}
    if not fingerprints:
        raise ValueError("Profile has no signing certificates")
    return {APP_ID: app_id, TEAM: team, HID: True}, fingerprints


def signing_key(identity, fingerprints):
    listing = run(SECURITY, "find-identity", "-v", "-p", "codesigning").decode()
    entries = re.findall(r'^\s*\d+\)\s+([0-9a-fA-F]{40})\s+"([^"]+)"\s*$', listing, re.M)
    keys = {key.upper() for key, name in entries if name == identity} & fingerprints
    if len(keys) != 1:
        raise ValueError("Expected one valid signing identity matching the profile certificate")
    return keys.pop()


def prepare(app, host_id):
    contents = app / "Contents"
    if any(p.is_symlink() for p in app.rglob("*")):
        raise ValueError("Expected a stock XDesk bundle with no symbolic links")
    info = plistlib.loads((contents / "Info.plist").read_bytes())
    if info.get("CFBundleIdentifier") != "io.xdesk.client" or host_id == info["CFBundleIdentifier"]:
        raise ValueError("Use the stock XDesk application and a separate helper bundle ID")
    host = contents / "Resources/xdesk-host"
    viewer = contents / "Resources/xdesk-viewer"
    for exe in (host, viewer, contents / "MacOS/xdesk-client"):
        if not exe.is_file() or not exe.stat().st_mode & 0o111:
            raise ValueError(f"Missing executable: {exe.name}")
    if (contents / "embedded.provisionprofile").exists() or info.get("CFBundleExecutable") != "xdesk-client":
        raise ValueError("Expected the original XDesk release bundle")
    # Refuse to silently drop or transfer existing main-app permissions.
    existing = run(CODESIGN, "--display", "--entitlements", "-", "--xml", app).strip()
    if existing and plistlib.loads(existing):
        raise ValueError("Expected the stock app without custom entitlements")
    helper = contents / "Helpers/XDeskHost.app"
    if helper.exists():
        raise ValueError("XDeskHost.app already exists")
    macos = helper / "Contents/MacOS"
    macos.mkdir(parents=True)
    exe = host.rename(macos / host.name)
    metadata = {k: info[k] for k in ("CFBundleVersion", "CFBundleShortVersionString")}
    metadata.update({k: v for k, v in info.items() if k.endswith("UsageDescription") or k == "LSMinimumSystemVersion"})
    metadata.update(CFBundleExecutable=exe.name, CFBundleIdentifier=host_id, CFBundleName="XDeskHost",
                    CFBundlePackageType="APPL", LSUIElement=True)
    (helper / "Contents/Info.plist").write_bytes(plistlib.dumps(metadata))
    return viewer, helper, exe


def package(app, profile, identity, host_id, output_dir):
    app = app.resolve(strict=True)
    output = output_dir.parent.resolve(strict=True) / output_dir.name
    if app.name != "XDesk.app" or not app.is_dir():
        raise ValueError("Expected XDesk.app")
    # macOS volumes may be case-insensitive. Compare directory identities.
    if output.exists() or output.is_symlink() or any(p.samefile(app) for p in output.parents):
        raise ValueError("Choose a new output directory outside the source app")
    if not profile.is_file():
        raise ValueError("Supply an approved provisioning profile")
    with tempfile.TemporaryDirectory(prefix=".xdesk-hid-", dir=output.parent) as temp:
        stage = Path(temp)
        bundle = stage / app.name
        shutil.copytree(app, bundle, symlinks=True)
        viewer, helper, host = prepare(bundle, host_id)
        embedded = helper / "Contents/embedded.provisionprofile"
        shutil.copyfile(profile, embedded)
        data = plistlib.loads(run(SECURITY, "cms", "-D", "-i", embedded))
        entitlements, fingerprints = profile_settings(data, identity, host_id)
        key = signing_key(identity, fingerprints)
        permissions = stage / "host.entitlements"
        permissions.write_bytes(plistlib.dumps(entitlements))

        # Sign inside out. A recursive signing pass would replace the helper's grants.
        sign = (CODESIGN, "--force", "--options", "runtime", "--timestamp", "--sign", key)
        run(*sign, viewer)
        run(*sign, "--entitlements", permissions, helper)
        run(*sign, bundle)
        # Check the Apple certificate chain, not just an identity's display name.
        requirement = ('anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists '
                       'and certificate leaf[field.1.2.840.113635.100.6.1.13] exists '
                       f'and certificate leaf[subject.OU] = "{entitlements[TEAM]}"')
        for target in (viewer, helper, bundle):
            run(CODESIGN, "--verify", "--strict", "--deep", "-R=" + requirement, target)
        if run(host, "-gamepad-capability", timeout=15) != b"granted\n":
            raise ValueError("Signed xdesk-host did not confirm its virtual HID entitlement")

        # mkdir is exclusive, including if another process won the race during signing.
        output.mkdir()
        try:
            return bundle.rename(output / bundle.name)
        except BaseException:
            output.rmdir()
            raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--app", required=True, type=Path, help="Original XDesk.app")
    parser.add_argument("--profile", required=True, type=Path, help="Helper's Apple Developer ID provisioning profile")
    parser.add_argument("--identity", required=True, help="Full Developer ID Application certificate name")
    parser.add_argument("--host-id", required=True, help="Explicit helper bundle ID, without App ID prefix")
    parser.add_argument("--output-dir", required=True, type=Path, help="New directory under an existing parent")
    args = parser.parse_args()
    if sys.platform != "darwin":
        parser.error("Packaging requires macOS")
    try:
        print(package(**vars(args)))
    except (OSError, ValueError, KeyError, TypeError, AttributeError, plistlib.InvalidFileException,
            subprocess.SubprocessError) as error:
        parser.exit(1, f"Packaging failed: {error}\n")


if __name__ == "__main__":
    main()
