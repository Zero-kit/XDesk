#!/usr/bin/env python3
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import mock_open, patch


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
    names += [name + ".ed25519" for name in names
              if name.endswith(("-setup.exe", ".msi", ".dmg", ".deb", ".AppImage", ".apk"))]
    return {
        "tagName": tag, "isDraft": draft, "isPrerelease": "-" in tag, "databaseId": 1,
        "assets": [{"name": name, "state": "uploaded", "size": 100, "digest": "sha256:" + "a" * 64} for name in names],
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

    def test_missing_update_signature_blocks_draft(self):
        tag = "v1.2.3"
        for name in ("XDesk.dmg", f"XDesk-android-{tag}.apk"):
            draft = release(tag, draft=True)
            draft["assets"] = [a for a in draft["assets"] if a["name"] != name + ".ed25519"]
            with self.assertRaisesRegex(ValueError, "ed25519"):
                promotion.check_release(draft, tag, draft=True)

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

    def test_publish_draft_checks_main_ci_for_stable_only(self):
        repo = "Zero-kit/XDesk"
        for tag, prerelease in [("v0.6.2", False), ("v0.6.2-dev.2", True)]:
            with (self.subTest(tag=tag),
                  patch.dict("os.environ", {"GITHUB_REPOSITORY": repo}),
                  patch("sys.argv", ["promote-release-image.py", tag, "--publish-draft"]),
                  patch.object(promotion, "gh_json", side_effect=[release(tag, draft=True), [release(tag)["assets"]], [[]]]),
                  patch("builtins.open", mock_open(read_data='{"androidVersionCode": 17}')),
                  patch.object(promotion.subprocess, "check_output", return_value="release-commit\n"),
                  patch.object(promotion, "wait_for_stable_ci") as wait_for_ci,
                  patch.object(promotion.subprocess, "run") as publish):
                promotion.main()
                if prerelease:
                    wait_for_ci.assert_not_called()
                else:
                    wait_for_ci.assert_called_once_with(repo, "release-commit")
                publish.assert_called_once_with(
                    ["gh", "release", "edit", tag, "--repo", repo, "--draft=false",
                     f"--prerelease={str(prerelease).lower()}"], check=True,
                )

    def test_draft_publish_leaves_incomplete_draft_intact_and_can_be_retried(self):
        tag = "v0.6.2"
        incomplete = release(tag, draft=True)
        incomplete["assets"].pop()
        mismatched = release(tag, draft=True)
        next(asset for asset in mismatched["assets"] if asset["name"].endswith(".apk"))["digest"] = "sha256:" + "b" * 64
        for candidate in (incomplete, mismatched, release(tag)):
            with (self.subTest(draft=candidate["isDraft"]),
                  patch.dict("os.environ", {"GITHUB_REPOSITORY": "Zero-kit/XDesk"}),
                  patch("sys.argv", ["promote-release-image.py", tag, "--publish-draft"]),
                  patch.object(promotion, "gh_json", side_effect=[candidate, [candidate["assets"]]]),
                  patch("builtins.open", mock_open(read_data='{"androidVersionCode": 17}')),
                  patch.object(promotion.subprocess, "run") as publish):
                if candidate["isDraft"]:
                    with self.assertRaises(SystemExit):
                        promotion.main()
                else:
                    promotion.main()
                publish.assert_not_called()

    def test_draft_validates_assets_on_later_pages(self):
        tag = "v0.6.2"
        repo = "Zero-kit/XDesk"
        candidate = release(tag, draft=True)
        assets = candidate.pop("assets")
        extra = [{"name": f"extra-{i}", "state": "uploaded", "size": 1} for i in range(100)]
        with (patch.dict("os.environ", {"GITHUB_REPOSITORY": repo}),
              patch("sys.argv", ["promote-release-image.py", tag, "--check-draft"]),
              patch("builtins.open", mock_open(read_data='{"androidVersionCode": 17}')),
              patch.object(promotion, "gh_json", side_effect=[candidate, [extra, assets]]) as query):
            promotion.main()
        self.assertEqual(query.call_args.args, (
            "api", "--paginate", "--slurp", f"repos/{repo}/releases/1/assets?per_page=100",
        ))

    def test_main_ci_waits_for_success_on_the_exact_push(self):
        run = {"status": "completed", "conclusion": "success", "html_url": "https://example.com/ci"}
        with (patch.object(promotion, "gh_json", side_effect=[
                  {"workflow_runs": []}, {"workflow_runs": [run]}]) as query,
              patch.object(promotion.time, "sleep") as sleep):
            promotion.wait_for_stable_ci("Zero-kit/XDesk", "release-commit")
        sleep.assert_called_once_with(15)
        self.assertEqual(query.call_args.args, (
            "api", "--method", "GET", "repos/Zero-kit/XDesk/actions/workflows/ci.yml/runs",
            "-f", "branch=main", "-f", "event=push", "-f", "head_sha=release-commit", "-F", "per_page=1",
        ))
        with (patch.object(promotion, "gh_json", return_value={"workflow_runs": []}),
              patch.object(promotion.time, "sleep") as sleep):
            self.assertFalse(promotion.stable_ci_succeeded("Zero-kit/XDesk", "release-commit", promotion.gh_json))
            sleep.assert_not_called()
        failed = {**run, "conclusion": "failure"}
        with patch.object(promotion, "gh_json", return_value={"workflow_runs": [failed]}):
            with self.assertRaisesRegex(ValueError, "finished with failure"):
                promotion.wait_for_stable_ci("Zero-kit/XDesk", "release-commit")

    def test_publish_rechecks_build_code_after_approval(self):
        tag = "v0.6.3"
        previous_tag = "v0.6.3-dev.4"
        previous = {**listed(previous_tag), "assets": release(previous_tag)["assets"]}
        with (patch.dict("os.environ", {"GITHUB_REPOSITORY": "Zero-kit/XDesk"}),
              patch("sys.argv", ["promote-release-image.py", tag, "--publish-draft"]),
              patch("builtins.open", mock_open(read_data='{"androidVersionCode": 17}')),
              patch.object(promotion, "gh_json", side_effect=[
                  release(tag, draft=True), [release(tag)["assets"]], [[previous]],
              ]),
              patch.object(promotion.subprocess, "check_output", return_value="release-commit"),
              patch.object(promotion, "wait_for_stable_ci"),
              patch.object(promotion.subprocess, "run") as publish):
            with self.assertRaises(SystemExit):
                promotion.main()
        publish.assert_not_called()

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
                  patch.object(promotion, "gh_json", side_effect=[release(tag), [release(tag)["assets"]], pages]),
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
