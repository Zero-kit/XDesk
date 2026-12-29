"""Check packaged Tauri IPC grants against the real window labels and handler list."""
import fnmatch
import json
from pathlib import Path
import tomllib
import unittest

DESKTOP = Path(__file__).resolve().parents[1] / "client" / "src-tauri"
PERMISSIONS = {
    rule["identifier"]: set(rule["commands"]["allow"])
    for rule in tomllib.loads((DESKTOP / "permissions/desktop.toml").read_text())["permission"]
}
CAPABILITIES = [json.loads(path.read_text()) for path in (DESKTOP / "capabilities").glob("*.json")]


def commands(label):
    result = set()
    for capability in CAPABILITIES:
        if any(fnmatch.fnmatchcase(label, pattern) for pattern in capability["windows"]):
            for name in capability["permissions"]:
                if not name.startswith("core:"):
                    result.update(PERMISSIONS[name])
    return result


class DesktopPermissions(unittest.TestCase):
    def test_grant_every_registered_command_explicitly(self):
        source = (DESKTOP / "src/lib.rs").read_text()
        body = source.split("tauri::generate_handler![", 1)[1].split("])", 1)[0]
        registered = {item.strip().split("::")[-1] for item in body.split(",") if item.strip()}
        self.assertEqual(registered, commands("main") | commands("server-approval-1"))
        self.assertFalse(commands("other"))

    def test_server_confirmation_is_exclusive_to_the_native_child(self):
        self.assertEqual(commands("server-approval-1"), {"answer_server_approval"})
        for label in ("main", "host-sessions", "stream-x", "tool-files-x", "tool-port_forward-x"):
            self.assertNotIn("answer_server_approval", commands(label))

    def test_window_operations(self):
        for label in ("tool-terminal-x-2", "tool-files-x", "stream-x", "tool-workspace-x", "tool-port_forward-x"):
            granted = commands(label)
            self.assertLessEqual({"open_tool_window", "open_stream_window", "open_native_viewer",
                                  "get_server_tls_state", "close_current_window"}, granted)
            self.assertFalse(PERMISSIONS["manage-desktop"] & granted)
            self.assertEqual("local_read" in granted, label == "tool-files-x")
            self.assertEqual("open_external_url" in granted, label == "tool-port_forward-x")
        self.assertEqual(commands("host-sessions"), PERMISSIONS["session-badge"])
        for name in ("start_host_agent", "install_windows_service", "install_update",
                     "endpoint_pairing", "set_custom_server_url", "update_host_config", "install_virtual_driver"):
            self.assertIn(name, PERMISSIONS["manage-desktop"])

    def test_csp_starts_with_only_local_ipc(self):
        config = json.loads((DESKTOP / "tauri.conf.json").read_text())
        policy = config["app"]["security"]["csp"].split(";")
        connect = next(row.split() for row in policy if row.strip().startswith("connect-src "))
        self.assertEqual(connect, ["connect-src", "'self'", "ipc:", "http://ipc.localhost"])
        self.assertFalse(config["app"]["windows"][0]["create"])


if __name__ == "__main__":
    unittest.main()
