#!/usr/bin/env python3
import importlib.util
import json
from pathlib import Path
import runpy
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location("release_policy", Path(__file__).with_name("release-policy.py"))
policy = importlib.util.module_from_spec(spec)
spec.loader.exec_module(policy)
TAG = "v0.6.3"
PREVIEW = TAG + "-dev.2"
REPO = "Zero-kit/XDesk"


class ReleasePolicyTests(unittest.TestCase):
    def test_generated_files_use_the_selected_ref(self):
        def show(command, spec):
            self.assertEqual(command, "show")
            self.assertTrue(spec.startswith("preview:"))
            path = spec.split(":", 1)[1]
            data = Path(path).read_text(encoding="utf-8")
            if path == "client/src-tauri/tauri.conf.json":
                return data.replace("XDesk", "PreviewFixture")
            return data

        release = json.loads(Path(policy.RELEASE_CONFIG).read_text(encoding="utf-8"))
        with patch.object(policy, "git", side_effect=show):
            files = policy.generated_from("preview", release)
        self.assertIn("PreviewFixture", files["client/src-tauri/tauri.conf.json"])

    def test_prepare_requires_a_main_ci_run_but_can_build_while_it_runs(self):
        completed = {"status": "completed", "conclusion": "success", "html_url": "https://example.com/ci"}
        with patch.object(policy, "git", return_value="tagged-commit\n"):
            for runs, error in (
                ([], "No main push CI run found"),
                ([{"status": "queued"}], None),
                ([{"status": "in_progress"}], None),
                ([completed], None),
                ([{**completed, "conclusion": "failure"}], "finished with failure"),
            ):
                with (self.subTest(runs=runs),
                      patch.object(policy, "gh", return_value={"workflow_runs": runs}) as gh,
                      patch("builtins.print") as log):
                    if error:
                        with self.assertRaisesRegex(ValueError, error):
                            policy.check_prepare_ci(TAG, REPO)
                    else:
                        policy.check_prepare_ci(TAG, REPO)
                        self.assertIn("pending" if runs[0] != completed else "Verified", log.call_args.args[0])
                    self.assertIn("head_sha=tagged-commit", gh.call_args.args)
        with patch.object(policy, "gh") as gh:
            policy.check_prepare_ci(PREVIEW, REPO)
            gh.assert_not_called()

    def test_public_notes_hide_internal_trailers(self):
        redact = runpy.run_path(str(Path(__file__).with_name("gen-release-notes.py")))["public_commit_body"]
        self.assertEqual(
            redact("Public change\n\nVerified-From: v0.6.3-dev.2\n"
                   " folded detail\nrelease-hotfix: true\nCo-authored-by: contributor"),
            "Public change\n\nCo-authored-by: contributor",
        )
        self.assertEqual(redact("Release-Hotfix: true"), "")

    def test_preview_needs_no_approval(self):
        with patch.object(policy, "gh", return_value=[[]]):
            self.assertFalse(policy.requires_approval(PREVIEW, REPO))

    def test_published_build_code_uses_both_channels_and_all_pages(self):
        def published(tag, code):
            return {"tag_name": tag, "draft": False, "assets": [
                {"name": f"XDesk-android-{tag}.apk", "digest": "sha256:" + "a" * 64, "state": "uploaded", "size": 100},
                {"name": f"XDesk-android-build-{code}-{'a' * 64}.txt", "state": "uploaded", "size": 100},
            ]}
        history = [[published("v0.6.2", 20)], [published("v0.6.3-dev.1", 24),
                                              {**published("v0.6.3", 30), "draft": True}]]
        for tag in (TAG, PREVIEW):
            with self.subTest(tag=tag):
                with self.assertRaisesRegex(ValueError, r"24 must exceed published build 24"):
                    policy.check_published_baseline(history, tag, 24)
                self.assertEqual(len(policy.check_published_baseline(history, tag, 25)), 2)
        with self.assertRaisesRegex(ValueError, "must be newer"):
            policy.check_published_baseline(history, "v0.6.2-dev.6", 25)

    def test_legacy_releases_without_markers_still_set_stable_version_floor(self):
        history = [[{"tag_name": "v0.6.2", "draft": False, "assets": []}]]
        with self.assertRaisesRegex(ValueError, "must be newer"):
            policy.check_published_baseline(history, "v0.6.2-dev.6", 23)

    def test_stable_requires_one_preview_or_explicit_hotfix(self):
        for trailers in ("", "Verified-From: x\nVerified-From: y\n", "Release-Hotfix: false\n"):
            with self.subTest(trailers=trailers), patch.object(policy, "git", return_value=trailers), patch.object(policy, "gh", return_value=[[]]):
                with self.assertRaisesRegex(ValueError, "Declare exactly one"):
                    policy.requires_approval(TAG, REPO)
        with (patch.object(policy, "git", return_value="Release-Hotfix: true\n"),
              patch.object(policy, "gh", return_value=[[]])):
            self.assertTrue(policy.requires_approval(TAG, REPO))

    def test_ordinary_and_sensitive_paths_relative_to_previous_stable(self):
        published = [[{"tag_name": "v0.6.2", "draft": False, "prerelease": False, "assets": []}]]
        for path, expected in [
            ("web/src/pages/DevicesPage.tsx", False),
            ("server/internal/store/future_migration.go", True),
            (".github/workflows/release-server.yml", True),
            (".github/workflows/ci.yml", True),
            ("scripts/build-macos-app.sh", True),
            ("scripts/build-desktop.mjs", True),
            ("scripts/build-android-aar.sh", True),
            ("client/src-tauri/windows/uninstall.wxs", True),
            ("client/src-tauri/src/prepare_windows_update.ps1", True),
            ("client/src-tauri/src/uninstall_windows.ps1", True),
            ("web/src/hooks/useRemoteDesktopUpdate.ts", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/data/RemoteUpdateTask.kt", True),
            ("scripts/sync-config.py", True),
            ("scripts/fetch-windows-ffmpeg.py", True),
            ("config/windows-ffmpeg.json", True),
            ("server/internal/hostcredential/credential.go", True),
            ("server/internal/relaywire/channel.go", True),
            ("client/src-tauri/permissions/desktop.toml", True),
            ("client/src-tauri/src/desktop_access.rs", True),
            ("client/src-tauri/src/desktop_network.rs", True),
            ("client/src-tauri/src/server_tls.rs", True),
            ("client/src-tauri/src/server_approval.rs", True),
            ("web/src/components/auth/ServerApproval.tsx", True),
            ("web/src/components/Digest.tsx", True),
            ("web/src/main.tsx", True),
            ("web/src/lib/secureRelay.ts", True),
            ("web/src/lib/pairing.ts", True),
            ("client/src-tauri/src/pairing.rs", True),
            ("server/internal/endpointkey/key.go", True),
            ("server/internal/hostagent/terminal/pty_common.go", True),
            ("server/internal/hostagent/filetransfer/file_transfer.go", True),
            ("server/internal/hostagent/input/text_queue.go", True),
            ("server/internal/viewer/clipboard/state.go", True),
            ("server/internal/portforward/signaling.go", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/data/EndpointPairing.kt", True),
            ("web/src/components/auth/ServerConnection.tsx", True),
            ("server/internal/stream/tls.go", True),
            ("server/pkg/mobilecore/mobilecore.go", True),
            ("server/internal/hostagent/winservice/device_identity.go", True),
            ("server/internal/hostagent/winservice/credentials_windows.go", True),
            ("server/internal/hostagent/winservice/install_windows.go", True),
            ("server/internal/hostagent/winservice/service_windows.go", True),
            ("server/internal/hostagent/winservice/worker_windows.go", True),
            ("server/internal/hostagent/host_credential.go", True),
            ("server/cmd/xdesk-host/main.go", True),
            ("server/cmd/xdesk-viewer/main.go", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/data/ServerCertTrust.kt", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/ui/ServerCertificateDialog.kt", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/ui/LoginServerPanel.kt", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/ui/components/DigestCard.kt", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/data/PrefsStore.kt", True),
            ("mobile/android/app/src/main/java/com/xdesk/mobile/data/XDeskApi.kt", True),
            ("mobile/android/app/src/main/res/xml/network_security_config.xml", True),
            (".github/workflows/publish-update-manifests.yml", True),
            ("scripts/smoke-release-image.sh", True),
            ("client/src-tauri/Info.plist", True),
            ("client/src-tauri/build.rs", True),
            ("client/src-tauri/capabilities/default.json", True),
            ("server/cmd/xdesk-server/main.go", True),
        ]:
            with (self.subTest(path=path),
                  patch.object(policy, "git", return_value=f"Verified-From: {PREVIEW}\n"),
                  patch.object(policy, "gh", return_value=published),
                  patch.object(policy, "verify_preview") as verify,
                  patch.object(policy, "changed_files", return_value=[path]) as changed):
                self.assertEqual(policy.requires_approval(TAG, REPO), expected)
                verify.assert_called_once_with(PREVIEW, TAG, REPO)
                changed.assert_called_once_with("refs/tags/v0.6.2", "HEAD")

    def test_preview_rejects_unreviewed_source_edits(self):
        fixture = '{"version":"0.6.3-dev.2","androidVersionCode":23,"githubRepo":"Zero-kit/XDesk"}'
        current = '{"version":"0.6.3","androidVersionCode":24,"githubRepo":"Zero-kit/XDesk"}'
        with (patch.object(policy, "git", side_effect=["commit\n", "commit\n", fixture]),
              patch.object(policy.Path, "read_text", return_value=current),
              patch.object(policy, "gh", return_value={"tagName": PREVIEW, "isDraft": False, "isPrerelease": True}),
              patch.object(policy, "generated_from", return_value={}),
              patch.object(policy, "changed_files", return_value=["web/src/App.tsx"])):
            with self.assertRaisesRegex(ValueError, "differs from the verified preview"):
                policy.verify_preview(PREVIEW, TAG, REPO)

    def test_missing_history_file_reports_a_policy_error(self):
        fixture = '{"version":"0.6.3-dev.2","androidVersionCode":23,"githubRepo":"Zero-kit/XDesk"}'
        current = '{"version":"0.6.3","androidVersionCode":24,"githubRepo":"Zero-kit/XDesk"}'
        with (patch.object(policy, "git", side_effect=["commit\n", "commit\n", fixture, "", "100644 blob sha"]),
              patch.object(policy.Path, "read_text", return_value=current),
              patch.object(policy, "gh", return_value={"tagName": PREVIEW, "isDraft": False, "isPrerelease": True}),
              patch.object(policy, "generated_from", return_value={}),
              patch.object(policy, "changed_files", return_value=["config/release-history.json"])):
            with self.assertRaisesRegex(ValueError, "was added, removed"):
                policy.verify_preview(PREVIEW, TAG, REPO)


if __name__ == "__main__":
    unittest.main()
