#!/usr/bin/env python3
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


class UploadReleaseAssetsTests(unittest.TestCase):
    def run_upload(self, view, upload):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            gh = root / "gh"
            gh.write_text("""#!/usr/bin/env python3
import json, os, sys
from pathlib import Path
log = Path("calls")
calls = [json.loads(line) for line in log.read_text().splitlines()] if log.exists() else []
action, *args = sys.argv[2:]
plans = json.loads(os.environ["MOCK_GH"])
if action == "view":
    index = sum(call[0] == "view" for call in calls)
    plan = plans["view"]
    outcome = plan[min(index, len(plan) - 1)]
    with log.open("a") as file:
        print(json.dumps([action, outcome]), file=file)
    if outcome == "missing":
        sys.exit(1)
    print(outcome)
elif action == "upload":
    assert "--clobber" in args and args[-2] == "--"
    asset = args[-1]
    index = calls.count([action, asset])
    with log.open("a") as file:
        print(json.dumps([action, asset]), file=file)
    sys.exit(1 if index < plans["upload"].get(asset, 0) else 0)
else:
    sys.exit("unexpected gh operation")
""")
            sleep = root / "sleep"
            sleep.write_text('#!/bin/sh\nprintf "%s\\n" "$1" >> delays\n')
            gh.chmod(0o700)
            sleep.chmod(0o700)
            assets = ["first.pkg", "second file.zip"]
            for asset in assets:
                (root / asset).touch()
            result = subprocess.run(
                ["bash", str(Path(__file__).with_name("upload-release-assets.sh").resolve()), *assets],
                cwd=root, capture_output=True, text=True, timeout=10,
                env={**os.environ, "PATH": str(root) + os.pathsep + os.environ["PATH"],
                     "GITHUB_REF": "refs/tags/v1.2.3", "GITHUB_REF_NAME": "v1.2.3",
                     "GITHUB_REPOSITORY": "example/fixture", "MOCK_GH": json.dumps({"view": view, "upload": upload})})
            operations = [json.loads(line) for line in (root / "calls").read_text().splitlines()]
            amounts = (root / "delays").read_text().splitlines() if (root / "delays").exists() else []
            return result, [name for action, name in operations if action == "upload"], amounts

    def test_upload_retries_only_the_failed_asset(self):
        result, uploads, delays = self.run_upload(["missing", "true"], {"second file.zip": 2})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(uploads, ["first.pkg"] + ["second file.zip"] * 3)
        self.assertEqual(delays, ["15", "5", "10"])

    def test_upload_stops_after_four_attempts(self):
        result, uploads, delays = self.run_upload(["true"], {"first.pkg": 4})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("after 4 attempts", result.stderr)
        self.assertEqual(uploads, ["first.pkg"] * 4)
        self.assertEqual(delays, ["5", "10", "20"])

    def test_retry_cannot_clobber_a_published_release(self):
        result, uploads, delays = self.run_upload(["true", "true", "false"], {"first.pkg": 1})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("already public", result.stderr)
        self.assertEqual(uploads, ["first.pkg"])
        self.assertEqual(delays, ["5"])

    def test_wait_does_not_upload_to_a_public_release(self):
        result, uploads, delays = self.run_upload(["false"], {})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("already public", result.stderr)
        self.assertEqual(uploads, [])
        self.assertEqual(delays, [])

    def test_missing_draft_times_out_without_uploading(self):
        result, uploads, delays = self.run_upload(["missing"], {})
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Timed out waiting", result.stderr)
        self.assertEqual(uploads, [])
        self.assertEqual(delays, ["15"] * 29)


if __name__ == "__main__":
    unittest.main()
