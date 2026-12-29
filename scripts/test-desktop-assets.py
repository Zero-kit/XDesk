#!/usr/bin/env python3
"""Exercise the packaging guard with a small Vite-like build tree."""
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path


class DesktopAssets(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.dist = self.root / "dist"
        (self.dist / "assets").mkdir(parents=True)
        (self.dist / "index.html").write_text(
            '<link href="/assets/app.css"><script src="/assets/app.js"></script>')
        self.keys = ["index.html", "assets/app.css", "assets/app.js", "assets/page.js"]
        for key in self.keys[1:]:
            (self.dist / key).write_text(key)
        self.client = self.root / "client"
        self.client.write_bytes(b"\0".join(k.encode() for k in self.keys))

    def check(self, *args, error=None):
        guard = Path(__file__).with_name("check-desktop-assets.py")
        result = subprocess.run([sys.executable, guard, "--dist", self.dist, *args],
                                text=True, capture_output=True)
        if error:
            self.assertNotEqual(result.returncode, 0)
            self.assertIn(error, result.stderr)
        else:
            self.assertEqual(result.returncode, 0, result.stderr)
        return result.stdout.strip()

    def test_complete_build(self):
        self.check("--expected", self.check(), "--client", self.client)

    def test_missing_entry(self):
        (self.dist / "assets/app.css").unlink()
        self.check(error="Incomplete Web build")

    def test_missing_lazy_chunk_in_client(self):
        self.client.write_bytes(b"\0".join(k.encode() for k in self.keys[:-1]))
        self.check("--expected", self.check(), "--client", self.client, error="assets/page.js")

    def test_changed_during_build(self):
        before = self.check()
        (self.dist / "assets/page.js").write_text("new")
        self.check("--expected", before, "--client", self.client, error="changed during packaging")


if __name__ == "__main__":
    unittest.main()
