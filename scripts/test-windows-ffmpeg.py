#!/usr/bin/env python3
"""Exercise the actual downloader with local byte streams and no network."""

from contextlib import redirect_stderr, redirect_stdout
import hashlib
import importlib.util
from io import BytesIO, StringIO
import json
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest
from unittest.mock import patch
from urllib.request import Request

spec = importlib.util.spec_from_file_location("ffmpeg", Path(__file__).with_name("fetch-windows-ffmpeg.py"))
ffmpeg = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ffmpeg)
ARCHIVE = b"fixture-archive"
MIRROR = "https://mirror.example.net/media/windows/"


class WindowsFFmpegTests(unittest.TestCase):
    def setUp(self):
        self.temp = TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.dest = Path(self.temp.name) / "windows.zip"
        self.pin = ffmpeg.read_pin()
        self.pin["sha256"] = hashlib.sha256(ARCHIVE).hexdigest()
        self.suffix = self.pin["tag"] + "/" + self.pin["asset"]

    def fetch(self, mirror, replies):
        errors = StringIO()
        with (patch.object(ffmpeg, "PIN") as pin,
              patch.object(ffmpeg, "build_opener") as builder,
              redirect_stdout(StringIO()), redirect_stderr(errors)):
            pin.read_text.return_value = json.dumps(self.pin)
            builder.return_value.open.side_effect = replies
            ffmpeg.fetch(self.dest, mirror)
            urls = [call.args[0] for call in builder.return_value.open.call_args_list]
        self.assertEqual(self.dest.read_bytes(), ARCHIVE)
        self.assertEqual(list(self.dest.parent.iterdir()), [self.dest])
        return urls, errors.getvalue()

    def test_official_default_and_optional_mirror(self):
        urls, errors = self.fetch("", [BytesIO(ARCHIVE)])
        self.assertEqual(urls, [ffmpeg.OFFICIAL + "/" + self.suffix])
        self.assertFalse(errors)
        urls, errors = self.fetch(MIRROR, [BytesIO(ARCHIVE)])
        self.assertEqual(urls, [MIRROR + self.suffix])
        self.assertFalse(errors)

    def test_download_or_digest_failure_uses_only_verified_upstream(self):
        for error in [TimeoutError("secret-location"), BytesIO(b"wrong archive")]:
            with self.subTest(error=error):
                urls, errors = self.fetch(MIRROR, [error, BytesIO(ARCHIVE)])
                self.assertEqual(urls, [MIRROR + self.suffix, ffmpeg.OFFICIAL + "/" + self.suffix])
                self.assertIn("::warning::", errors)
                self.assertNotIn("secret-location", errors)
                if isinstance(error, BytesIO):
                    self.assertIn("SHA-256 mismatch", errors)

    def test_failed_upstream_never_publishes_archive(self):
        with self.assertRaisesRegex(SystemExit, "SHA-256 mismatch"):
            self.fetch(MIRROR, [BytesIO(b"modified"), BytesIO(b"modified")])
        self.assertEqual(list(self.dest.parent.iterdir()), [])

    def test_reject_invalid_prefixes_without_contacting_them(self):
        for bad in ["http://example.org", "file:///tmp", "https://user:pass@example.org",
                    "https://example.org/?token=secret", "https://example.org/#fragment",
                    "https://example.org/\n", "https://example.org:99999", "https://"]:
            with self.subTest(bad=bad):
                urls, errors = self.fetch(bad, [BytesIO(ARCHIVE)])
                self.assertEqual(urls, [ffmpeg.OFFICIAL + "/" + self.suffix])
                self.assertIn("::warning::", errors)
                self.assertNotIn(bad, errors)

    def test_redirect_requires_https(self):
        handler = ffmpeg.SecureRedirect()
        args = (Request(MIRROR), None, 302, "Found", {})
        with self.assertRaises(ValueError):
            handler.redirect_request(*args, "http://example.org/file")
        signed = "https://example.org/file?signature=temp"
        self.assertEqual(handler.redirect_request(*args, signed).full_url, signed)

    def test_bad_config_never_starts_download(self):
        for field, value in [("asset", "../x"), ("tag", "latest"), ("sha256", ""), ("asset", None)]:
            with (self.subTest(field=field),
                  patch.object(ffmpeg, "PIN") as pin,
                  patch.object(ffmpeg, "build_opener") as builder):
                pin.read_text.return_value = json.dumps({**self.pin, field: value})
                with self.assertRaisesRegex(ValueError, field):
                    ffmpeg.fetch(self.dest, MIRROR)
                builder.assert_not_called()


if __name__ == "__main__":
    unittest.main()
