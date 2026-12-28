#!/usr/bin/env python3
"""Exercise the release packager using only synthetic profiles and a fake toolchain."""

import datetime as dt
import hashlib
import importlib.util
import plistlib
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("pack", Path(__file__).with_name("package-macos-hid.py"))
pack = importlib.util.module_from_spec(spec)
spec.loader.exec_module(pack)

TEAM = "ABCDE12345"
APP = "io.example.xdesk.host"
IDENTITY = f"Developer ID Application: Example ({TEAM})"
CERT = b"synthetic developer id certificate"
KEY = hashlib.sha1(CERT).hexdigest().upper()
MINIMAL = {pack.HID: True, pack.TEAM: TEAM, pack.APP_ID: f"{TEAM}.{APP}"}


class PackageTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.app = self.root / "XDesk.app"
        self.src = self.app / "Contents"
        self.out = self.root / "Release"
        self.profile = self.root / "Approved.provisionprofile"
        self.profile.write_bytes(b"fake CMS")
        self.data = {
            "TeamIdentifier": [TEAM], "Platform": ["OSX"], "ProvisionsAllDevices": True,
            "DeveloperCertificates": [CERT], "ApplicationIdentifierPrefix": [TEAM],
            "CreationDate": dt.datetime(2015, 1, 1), "ExpirationDate": dt.datetime(2099, 1, 1),
            "Entitlements": {**MINIMAL, "keychain-access-groups": ["*"], "unrelated": True},
        }
        for name in ("MacOS/xdesk-client", "Resources/xdesk-host", "Resources/xdesk-viewer"):
            path = self.src / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(name.encode())
            path.chmod(0o755)
        self.info = dict(CFBundleIdentifier="io.xdesk.client", CFBundleExecutable="xdesk-client",
                         CFBundleVersion="1.2.3", CFBundleShortVersionString="1.2.3",
                         LSMinimumSystemVersion="12.3", NSScreenCaptureUsageDescription="Screen")
        (self.src / "Info.plist").write_bytes(plistlib.dumps(self.info))
        self.identities = f'  1) {KEY} "{IDENTITY}"\n  1 valid identities found\n'.encode()
        self.probe = b"granted\n"
        self.calls = []
        self.original = self.snapshot()
        # Patch the lowest subprocess boundary. No test may invoke real macOS tools.
        runner = patch.object(pack.subprocess, "run", side_effect=self.command)
        runner.start()
        self.addCleanup(runner.stop)

    def snapshot(self):
        return {p.relative_to(self.root): p.read_bytes() if p.is_file() else None
                for p in self.root.rglob("*")}

    def command(self, args, **kwargs):
        self.assertTrue(kwargs["check"])
        self.assertEqual(kwargs["stdin"], subprocess.DEVNULL)
        self.calls.append(args)
        tool, operation = args[:2]
        result = b""
        if (tool, operation) == (pack.SECURITY, "cms"):
            self.assertEqual(args[-1].read_bytes(), b"fake CMS")
            result = plistlib.dumps(self.data)
        elif (tool, operation) == (pack.SECURITY, "find-identity"):
            result = self.identities
        elif (tool, operation) == (pack.CODESIGN, "--force"):
            self.assertNotIn("--deep", args)
            self.assertIn("--timestamp", args)
            self.assertIn("runtime", args)
            self.assertEqual(args[args.index("--sign") + 1], KEY)
            if args[-1].name == "XDeskHost.app":
                permissions = args[args.index("--entitlements") + 1]
                self.assertEqual(plistlib.loads(permissions.read_bytes()), MINIMAL)
            else:
                self.assertNotIn("--entitlements", args)
        elif (tool, operation) == (pack.CODESIGN, "--verify"):
            self.assertIn("--strict", args)
            self.assertIn("anchor apple generic", args[-2])
            self.assertIn("100.6.1.13", args[-2])
            self.assertIn(TEAM, args[-2])
        elif (tool, operation) == (pack.CODESIGN, "--display"):
            result = getattr(self, "existing", b"")
        elif operation == "-gamepad-capability":
            self.assertTrue(str(tool).endswith("/XDeskHost.app/Contents/MacOS/xdesk-host"))
            self.assertEqual(kwargs["timeout"], 15)
            if getattr(self, "race_output", False):
                self.out.mkdir()
                (self.out / "existing").write_text("keep")
            result = self.probe
        else:
            self.fail(f"Unexpected subprocess {args}")
        if operation == getattr(self, "fail_on", None):
            raise subprocess.CalledProcessError(1, args)
        return subprocess.CompletedProcess(args, 0, stdout=result)

    def package(self):
        return pack.package(self.app, self.profile, IDENTITY, APP, self.out)

    def test_only_new_bundle_is_published(self):
        bundle = self.package()
        self.assertEqual(bundle, self.out / "XDesk.app")
        self.assertEqual(list(self.out.iterdir()), [bundle])
        self.assertFalse((bundle / "Contents/Resources/xdesk-host").exists())
        helper = bundle / "Contents/Helpers/XDeskHost.app/Contents"
        self.assertEqual((helper / "MacOS/xdesk-host").read_bytes(), b"Resources/xdesk-host")
        self.assertEqual((helper / "embedded.provisionprofile").read_bytes(), b"fake CMS")
        info = plistlib.loads((helper / "Info.plist").read_bytes())
        self.assertEqual(info["CFBundleIdentifier"], APP)
        self.assertEqual(info["CFBundleExecutable"], "xdesk-host")
        for key in ("CFBundleVersion", "LSMinimumSystemVersion", "NSScreenCaptureUsageDescription"):
            self.assertEqual(info[key], self.info[key])
        for operation in ("--force", "--verify"):
            targets = [c[-1].name for c in self.calls if c[1] == operation]
            self.assertEqual(targets, ["xdesk-viewer", "XDeskHost.app", "XDesk.app"])
        self.assertEqual(self.calls[-1][1], "-gamepad-capability")
        remaining = self.snapshot()
        for name, payload in self.original.items():
            self.assertEqual(remaining[name], payload)

    def test_rejects_unapproved_profiles(self):
        for bad in (
            {"CreationDate": dt.datetime(2098, 1, 1)}, {"ExpirationDate": dt.datetime(2016, 1, 1)},
            {"ProvisionsAllDevices": False}, {"ProvisionedDevices": ["TEST"]}, {"Platform": ["iOS"]},
            {"TeamIdentifier": ["OTHER12345"]}, {"ApplicationIdentifierPrefix": ["OTHER12345"]},
            {"DeveloperCertificates": []}, {"Entitlements": {}},
            *({"Entitlements": {**MINIMAL, key: value}} for key, value in (
                (pack.HID, False), (pack.HID, 1), (pack.HID, "true"), (pack.TEAM, "OTHER12345"),
                (pack.APP_ID, TEAM + ".*"), (pack.APP_ID, TEAM + ".other.app"), ("get-task-allow", True))),
        ):
            with self.subTest(bad=bad), self.assertRaises(ValueError):
                pack.profile_settings({**self.data, **bad}, IDENTITY, APP)
        for name in ("-", "XDesk Local Sign", "Apple Development: Example (" + TEAM + ")"):
            with self.assertRaises(ValueError):
                pack.profile_settings(self.data, name, APP)

    def test_wrong_certificate_or_parent_entitlements_never_sign(self):
        self.identities = self.identities.replace(KEY.encode(), b"F" * 40)
        with self.assertRaises(ValueError):
            self.package()
        self.existing = plistlib.dumps({"com.apple.security.get-task-allow": True})
        with self.assertRaises(ValueError):
            self.package()
        self.assertNotIn("--force", [args[1] for args in self.calls])
        self.assertEqual(self.original, self.snapshot())

    def test_failed_tools_or_wrong_probe_leave_no_output(self):
        for operation in ("cms", "--force", "--verify", "-gamepad-capability"):
            self.fail_on = operation
            with self.subTest(operation=operation), self.assertRaises(subprocess.CalledProcessError):
                self.package()
            self.assertEqual(self.original, self.snapshot())
        self.fail_on = None
        for response in (b"unavailable\n", b"granted\nextra\n", b""):
            self.probe = response
            with self.assertRaises(ValueError):
                self.package()
            self.assertEqual(self.original, self.snapshot())

    def test_output_collision_missing_profile_and_symlinks(self):
        self.out.mkdir()
        marker = self.out / "existing"
        marker.write_text("keep")
        for output in (self.app, self.src / "staging", self.out):
            with self.assertRaises(ValueError):
                pack.package(self.app, self.profile, IDENTITY, APP, output)
        self.assertEqual(marker.read_text(), "keep")
        self.out = self.root / "New"
        (self.src / "Helpers").symlink_to(self.root, target_is_directory=True)
        with self.assertRaises(ValueError):
            self.package()
        self.profile.unlink()
        with self.assertRaises(ValueError):
            self.package()
        self.assertEqual(self.calls, [])
        self.assertFalse(self.out.exists())

    def test_concurrent_packager_wins_output_directory(self):
        self.race_output = True
        with self.assertRaises(FileExistsError):
            self.package()
        self.assertEqual((self.out / "existing").read_text(), "keep")
        self.assertFalse((self.out / "XDesk.app").exists())
        self.assertFalse(list(self.root.glob(".xdesk-hid-*")))


if __name__ == "__main__":
    unittest.main()
