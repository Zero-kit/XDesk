#!/usr/bin/env python3
import runpy
import unittest
from pathlib import Path


build_manifests = runpy.run_path(str(Path(__file__).with_name("build-update-manifests.py")))["build_manifests"]
REPO = "Zero-kit/XDesk"
CHECKSUM = "a" * 64


def release(tag, *, draft=False, bad_digest=False):
    root = f"https://github.com/{REPO}/releases/"
    apk = f"XDesk-android-{tag}.apk"
    names = [
        "xdesk-server-linux-amd64", "xdesk-server-linux-arm64", "xdesk-server-darwin-arm64",
        "xdesk-server-windows-amd64.exe", "SHA256SUMS.txt", "SHA256SUMS-windows.txt",
        "SHA256SUMS-linux.txt", "SHA256SUMS-macos.txt", "XDesk-setup.exe", "XDesk.msi",
        "XDesk.dmg", "XDesk.AppImage", "XDesk.deb", apk, f"XDesk-android-build-17-{CHECKSUM}.txt",
    ]
    return {
        "tag_name": tag, "draft": draft, "prerelease": "-" in tag, "html_url": f"{root}tag/{tag}",
        "published_at": "2026-12-22T00:00:00Z",
        "assets": [
            {"name": name, "state": "uploaded", "size": 1024,
             "browser_download_url": f"{root}download/{tag}/{name}",
             "digest": "sha256:" + ("b" * 64 if bad_digest and name == apk else CHECKSUM)}
            for name in names
        ],
    }


class ManifestTests(unittest.TestCase):
    def test_selects_complete_public_releases_in_precedence_order(self):
        releases = build_manifests([
            [release("v0.6.2-dev.2"), release("v0.6.3", draft=True), release("v0.6.4", bad_digest=True)],
            [release("v0.6.2-dev.10"), release("v0.6.1")],
        ], REPO)
        self.assertEqual([r["tag_name"] for r in releases["stable"]], ["v0.6.1"])
        self.assertEqual([r["tag_name"] for r in releases["preview"]], ["v0.6.2-dev.10", "v0.6.2-dev.2", "v0.6.1"])
        self.assertEqual(releases["preview"][0]["android_version_code"], 17)

    def test_refuses_to_replace_stable_catalog_with_empty_data(self):
        with self.assertRaisesRegex(ValueError, "No complete stable release"):
            build_manifests([[release("v0.6.2-dev.1")]], REPO)

    def test_important_marker_is_release_metadata_only(self):
        stable = release("v0.6.1")
        stable["body"] = '<!-- xdesk-update: {"important":true,"important_reason":"Crash fix"} -->\n\n### 更新内容\nRelease notes'
        preview = release("v0.6.2-dev.1")
        preview["body"] = '\n### 更新内容\n<!-- xdesk-update: {"important":true} -->\nPreview notes'
        manifests = build_manifests([[stable, preview]], REPO)
        self.assertTrue(manifests["stable"][0]["important"])
        self.assertEqual(manifests["preview"][1]["important_reason"], "Crash fix")
        self.assertEqual(manifests["stable"][0]["notes"], "Release notes")
        self.assertNotIn("important", manifests["preview"][0])
        self.assertEqual(manifests["preview"][0]["notes"], "Preview notes")


if __name__ == "__main__":
    unittest.main()
