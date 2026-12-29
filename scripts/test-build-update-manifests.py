#!/usr/bin/env python3
import json
from contextlib import redirect_stderr
from io import StringIO
import runpy
import unittest
from pathlib import Path
from unittest.mock import patch


build_manifests = runpy.run_path(str(Path(__file__).with_name("build-update-manifests.py")))["build_manifests"]
notes = runpy.run_path(str(Path(__file__).with_name("gen-release-notes.py")))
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
    def test_release_comparisons_follow_channel_and_version_order(self):
        previous = notes["find_prev_tag"]
        tags = "\n".join(["v0.6.1", "v0.6.2", "v0.6.2-dev.2", "v0.6.2-dev.10", "v0.6.3-dev.1", "vbad"])
        with patch.dict(previous.__globals__, git=lambda *args: tags):
            self.assertEqual(previous("v0.6.1"), "")
            self.assertEqual(previous("v0.6.2-dev.10"), "v0.6.2-dev.2")
            self.assertEqual(previous("v0.6.2"), "v0.6.1")
            self.assertEqual(previous("v0.6.3-dev.1"), "v0.6.2")

    def test_release_importance_survives_notes_and_catalog_generation(self):
        stable = release("v0.6.1")
        reason = "修复连接失败 --> 请升级"
        config = json.dumps({"important": True, "importantReason": reason})
        generate = notes["build_notes"]
        with patch.dict(generate.__globals__, git=lambda cmd, *args: config if cmd == "show" else ""):
            stable["body"] = generate(stable["tag_name"], REPO)
        entry = build_manifests([[stable]], REPO)["stable"][0]
        self.assertTrue(entry["important"])
        self.assertEqual(entry["important_reason"], reason)
        self.assertNotIn("xdesk-update", entry["notes"])
        self.assertNotIn("快速部署服务端", entry["notes"])

    def test_selects_complete_public_releases_in_precedence_order(self):
        warnings = StringIO()
        with redirect_stderr(warnings):
            releases = build_manifests([
                [release("v0.6.2-dev.2"), release("v0.6.3", draft=True), release("v0.6.4", bad_digest=True)],
                [release("v0.6.2-dev.10"), release("v0.6.1")],
            ], REPO)
        self.assertIn("Skipping published release v0.6.4", warnings.getvalue())
        self.assertIn("SHA-256", warnings.getvalue())
        self.assertEqual([r["tag_name"] for r in releases["stable"]], ["v0.6.1"])
        self.assertEqual([r["tag_name"] for r in releases["preview"]], ["v0.6.2-dev.10", "v0.6.2-dev.2", "v0.6.1"])
        self.assertEqual(releases["preview"][0]["android_version_code"], 17)

    def test_only_current_apk_marker_survives_a_rebuild(self):
        item = release("v0.6.2")
        current = item["assets"][-1]
        for code in (16, 17):
            old = f"XDesk-android-build-{code}-{'b' * 64}.txt"
            item["assets"].append({**current, "name": old,
                                   "browser_download_url": current["browser_download_url"].replace(current["name"], old)})
        manifests = build_manifests([[item]], REPO)
        for channel in ("stable", "preview"):
            assets = manifests[channel][0]["assets"]
            markers = [asset["name"] for asset in assets if asset["name"].startswith("XDesk-android-build-")]
            self.assertEqual(markers, [current["name"]])
            self.assertEqual(len(assets), len(item["assets"]) - 2)

    def test_unexpected_asset_url_is_reported(self):
        item = release("v0.6.2")
        item["assets"][0]["browser_download_url"] = "https://invalid.example/asset"
        warnings = StringIO()
        with redirect_stderr(warnings):
            manifest = build_manifests([[item, release("v0.6.1")]], REPO)
        self.assertEqual([r["tag_name"] for r in manifest["stable"]], ["v0.6.1"])
        self.assertIn("v0.6.2: unexpected release or asset URL", warnings.getvalue())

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
