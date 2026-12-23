#!/usr/bin/env python3
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location(
    "promote_release_image", Path(__file__).with_name("promote-release-image.py")
)
promotion = importlib.util.module_from_spec(spec)
spec.loader.exec_module(promotion)


def release(tag, draft=False):
    names = [
        "SHA256SUMS.txt", "xdesk-server-linux-amd64", "xdesk-server-linux-arm64",
        "xdesk-server-darwin-arm64", "xdesk-server-windows-amd64.exe", "SHA256SUMS-windows.txt",
        "SHA256SUMS-macos.txt", "SHA256SUMS-linux.txt", "XDesk-setup.exe", "XDesk.msi",
        "XDesk.dmg", "XDesk.deb", "XDesk.AppImage", f"XDesk-android-{tag}.apk",
        f"XDesk-android-build-17-{'a' * 64}.txt",
    ]
    return {
        "tagName": tag, "isDraft": draft, "isPrerelease": "-" in tag,
        "assets": [{"name": name, "state": "uploaded", "size": 100} for name in names],
    }


def listed(tag, draft=False):
    return {"tag_name": tag, "draft": draft, "prerelease": "-" in tag}


class PromoteReleaseImageTest(unittest.TestCase):
    def test_rejects_draft_and_incomplete_public_release(self):
        tag = "v0.6.2-dev.1"
        candidate = release(tag, draft=True)
        promotion.check_release(candidate, tag, draft=True)
        with self.assertRaisesRegex(ValueError, "must be public"):
            promotion.check_release(candidate, tag, draft=False)
        candidate["isDraft"] = False
        for asset in candidate["assets"]:
            if asset["name"] == "SHA256SUMS-macos.txt":
                asset["state"] = "starter"
            if asset["name"] == "XDesk.msi":
                asset["size"] = 0
        with self.assertRaisesRegex(ValueError, r"SHA256SUMS-macos\.txt.*\.msi"):
            promotion.check_release(candidate, tag, draft=False)

    def test_compares_all_pages_and_keeps_channels_separate(self):
        pages = [
            [listed("v0.6.2"), listed("v0.6.2-dev.99", draft=True), listed("v0.6.2-dev.02")],
            [listed("v0.6.2-dev.10"), listed("v0.6.1")],
        ]
        self.assertEqual(promotion.latest_published_tag(pages, "v0.6.2-dev.2", True), "v0.6.2-dev.10")
        self.assertEqual(promotion.latest_published_tag(pages, "v0.6.1", False), "v0.6.2")

    def test_candidate_is_allowed_before_list_api_catches_up(self):
        tag = "v0.6.2-dev.10"
        self.assertEqual(promotion.latest_published_tag([[listed("v0.6.2-dev.9")]], tag, True), tag)

    def test_cli_only_writes_floating_tag_for_newest_public_release(self):
        for tag, newer, channel in [
            ("v0.6.2-dev.2", None, "dev"),
            ("v0.6.2-dev.2", "v0.6.2-dev.10", "dev"),
            ("v0.6.2", None, "latest"),
        ]:
            pages = [[listed(newer)]] if newer else [[]]
            with (self.subTest(tag=tag, newer=newer),
                  patch.dict("os.environ", {"GITHUB_REPOSITORY": "Zero-kit/XDesk"}),
                  patch("sys.argv", ["promote-release-image.py", tag]),
                  patch.object(promotion, "gh_json", side_effect=[release(tag), pages]),
                  patch.object(promotion.subprocess, "run") as docker):
                promotion.main()
                if newer:
                    docker.assert_not_called()
                else:
                    image = "ghcr.io/zero-kit/xdesk-server"
                    docker.assert_called_once_with(
                        ["docker", "buildx", "imagetools", "create", "--tag",
                         f"{image}:{channel}", f"{image}:{tag[1:]}"], check=True,
                    )


if __name__ == "__main__":
    unittest.main()
