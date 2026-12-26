#!/usr/bin/env python3
"""Exercise the actual bump command against disposable package manifests."""
import json
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


class SharedConfigTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        for rel in ("scripts/sync-config.py", "scripts/bump-version.sh", "scripts/release_metadata.py",
                    "config/release.json", "config/stream.json",
                    "web/package.json", "web/package-lock.json",
                    "client/src-tauri/tauri.conf.json", "client/src-tauri/Cargo.toml",
                    "client/src-tauri/Cargo.lock",
                    "server/cmd/xdesk-viewer/windows.manifest"):
            dest = self.root / rel
            dest.parent.mkdir(parents=True, exist_ok=True)
            shutil.copyfile(ROOT / rel, dest)
        self.release = self.root / "config/release.json"
        self.sync()

    def sync(self, *args, success=True):
        run = subprocess.run([sys.executable, "scripts/sync-config.py", *args],
                             cwd=self.root, text=True, capture_output=True)
        self.assertEqual(run.returncode == 0, success, run.stderr)

    def test_local_video_limits(self):
        config = self.root / "config/stream.json"
        stream = json.loads(config.read_text())
        for invalid in ([], [0], [1000], [50001], [2500, 2000], [1500, 1500], ["2000"]):
            stream["videoLimitsKbps"] = invalid
            config.write_text(json.dumps(stream))
            self.sync(success=False)
        stream["videoLimitsKbps"] = [1800, 3600]
        config.write_text(json.dumps(stream))
        self.sync()
        for path in ("web/src/lib/product.ts",
                     "mobile/android/app/src/main/java/com/xdesk/mobile/stream/StreamGenerated.kt"):
            self.assertIn("1800, 3600", (self.root / path).read_text())

    def test_bump(self):
        old = json.loads(self.release.read_text())
        version = "9.8.7-rc.1" if old["version"] != "9.8.7-rc.1" else "9.8.7"
        for _ in range(2):
            subprocess.run(["bash", "scripts/bump-version.sh", version], cwd=self.root, check=True)
        self.sync("--check", "--tag", "v" + version)
        self.sync("--check", "--tag", "v" + old["version"], success=False)
        self.assertEqual(json.loads(self.release.read_text())["androidVersionCode"], old["androidVersionCode"] + 1)
        expected_code = old["androidVersionCode"] + 1
        tauri_cfg = json.loads((self.root / "client/src-tauri/tauri.conf.json").read_text())
        self.assertEqual(tauri_cfg["bundle"]["windows"]["wix"]["version"], f'{version.split("-")[0]}.{expected_code}')
        lock = json.loads((self.root / "web/package-lock.json").read_text())
        self.assertEqual(lock["version"], version)
        self.assertEqual(lock["packages"][""]["version"], version)
        for rel in ("client/src-tauri/Cargo.lock", "client/src-tauri/Cargo.toml",
                    "client/src-tauri/tauri.conf.json", "server/internal/product/config_generated.go",
                    "web/src/lib/product.ts", "web/package.json"):
            self.assertIn(f'"{version}"', (self.root / rel).read_text())
        self.assertIn(f'version="{version.split("-")[0]}.0"', (self.root / "server/cmd/xdesk-viewer/windows.manifest").read_text())

    def test_update_importance_belongs_to_one_version(self):
        release = json.loads(self.release.read_text())
        release.update(important=True, importantReason="修复升级失败")
        self.release.write_text(json.dumps(release))
        self.sync("--version", release["version"])
        self.assertEqual(json.loads(self.release.read_text()), release)

        self.sync("--version", release["version"] + "-next")
        bumped = json.loads(self.release.read_text())
        self.assertNotIn("important", bumped)
        self.assertNotIn("importantReason", bumped)
        self.sync("--check")

    def test_read_only_check_and_resync(self):
        config = self.root / "config/stream.json"
        stream = json.loads(config.read_text())
        stream["videoLimitsKbps"][0] = 1300
        stream["maxTransferFileMB"] = 77
        stream["localFileBlockBytes"] = 123456
        stream["displayPresets"][0]["refresh_rate"] = 75
        host = stream["desktopHost"]
        host["virtual_display_hz"] = 180 - host["virtual_display_hz"]
        config.write_text(json.dumps(stream))
        self.sync("--check", success=False)
        self.sync("--check", success=False)
        self.sync()
        self.sync("--check")
        for rel in ("client/src-tauri/src/product.rs", "server/internal/product/config_generated.go",
                    "web/src/lib/product.ts"):
            self.assertIn(str(host["virtual_display_hz"]), (self.root / rel).read_text())

        for rel in ("server/internal/product/config_generated.go", "web/src/lib/product.ts"):
            generated = (self.root / rel).read_text()
            self.assertIn(" = 77", generated)
        kotlin = self.root / "mobile/android/app/src/main/java/com/xdesk/mobile/stream/StreamGenerated.kt"
        self.assertIn("listOf(1300,", kotlin.read_text())
        for rel in ("client/src-tauri/src/product.rs", "web/src/lib/product.ts"):
            self.assertIn("123456", (self.root / rel).read_text())
        for rel, marker in (
                ("server/internal/displayprotocol/presets_generated.go", "RefreshRate: 75"),
                ("web/src/lib/product.ts", '"refresh_rate": 75'),
                ("mobile/android/app/src/main/java/com/xdesk/mobile/stream/DisplayPresetsGenerated.kt",
                 "WirelessDisplayMode(1920, 1080, 75)")):
            self.assertIn(marker, (self.root / rel).read_text())
        for key, value in (("maxTransferFileMB", 1025), ("unknownStreamField", 1)):
            config.write_text(json.dumps({**stream, key: value}))
            self.sync(success=False)

    def test_optional_update_metadata(self):
        base = json.loads(self.release.read_text())
        for key in ("important", "importantReason"):
            base.pop(key, None)
        for metadata in ({}, {"important": False}, {"important": True},
                         {"important": True, "importantReason": "修复升级失败"}):
            with self.subTest(metadata=metadata):
                self.release.write_text(json.dumps({**base, **metadata}))
                self.sync("--check")
        for metadata in ({"important": 1}, {"important": "false"}, {"importantReason": "missing flag"},
                         {"important": True, "importantReason": 42}, {"importance": True}):
            with self.subTest(metadata=metadata):
                self.release.write_text(json.dumps({**base, **metadata}))
                self.sync("--check", success=False)

    def test_reject_invalid_before_writing(self):
        before = self.release.read_bytes()
        for invalid in ("1.2", "1.2.3-rc..1", "1.02.3", "1.2.3-01"):
            self.sync("--version", invalid, success=False)
        (self.root / "client/src-tauri/Cargo.lock").write_text("")
        self.sync("--version", "1.2.3", success=False)
        self.assertEqual(self.release.read_bytes(), before)
        self.assertEqual((self.root / "web/package.json").read_bytes(), (ROOT / "web/package.json").read_bytes())


if __name__ == "__main__":
    unittest.main()
