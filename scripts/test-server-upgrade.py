#!/usr/bin/env python3
"""Exercise real server upgrades and restores without touching a deployment."""

import hashlib
import http.client
import json
import os
from pathlib import Path
import shutil
import socket
import sqlite3
import subprocess
import tempfile
import time
import unittest

ROOT = Path(__file__).resolve().parents[1]
STABLE, PREVIEW, CURRENT = "v0.6.3", "v0.6.4-dev.2", "current"
# The first schema 7 development snapshot has the same product version as PREVIEW.
TOTP = "86f19ac814e962e6d5e6844f7173684d271be06fea3a997dc1ef9ffbe0bf4c79"


class ServerUpgrade(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.data = self.root / "data"
        self.data.mkdir()
        self.db = self.data / "xdesk.db"
        self.binaries = {}
        self.has_totp = False
        for tag in (STABLE, PREVIEW, TOTP, CURRENT):
            source = ROOT
            if tag != CURRENT:
                source = self.root / tag
                source.mkdir()
                archive = self.root / "server.tar"
                subprocess.run(["git", "archive", "-o", archive, tag, "server"], cwd=ROOT, check=True)
                shutil.unpack_archive(archive, source)
            binary = self.root / (tag + ".bin")
            subprocess.run(["go", "build", "-o", binary, "./cmd/xdesk-server"],
                           cwd=source / "server", check=True)
            self.binaries[tag] = binary
        current = self.binaries[CURRENT]
        info = subprocess.check_output([current, "--version"], cwd=self.root, text=True,
                                       timeout=10, env={"XDESK_DB_PATH": str(self.db),
                                                        "XDESK_ADDR": "127.0.0.1:0", "XDESK_DISABLE_TURN": "true"})
        self.assertIn("schema=8", info)
        self.assertIn("sha256=" + hashlib.sha256(current.read_bytes()).hexdigest(), info)
        self.assertEqual(list(self.data.iterdir()), [])

    def boot(self, tag, version, reject=False):
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        env = {k: v for k, v in os.environ.items() if not k.startswith("XDESK_")}
        env.update(XDESK_DB_PATH=str(self.db), XDESK_ADDR=f"127.0.0.1:{port}", XDESK_DISABLE_TURN="true")
        with subprocess.Popen([self.binaries[tag]], cwd=self.root, env=env,
                              stdout=subprocess.DEVNULL, stderr=subprocess.PIPE, text=True) as server:
            try:
                if reject:
                    self.assertNotEqual(server.wait(timeout=10), 0)
                    self.assertIn(f"unsupported XDesk database schema {version}", server.stderr.read())
                else:
                    for _ in range(100):
                        self.assertIsNone(server.poll(), f"{tag} exited on startup")
                        conn = http.client.HTTPConnection("127.0.0.1", port, timeout=2)
                        try:
                            conn.request("GET", "/api/health")
                            health = json.load(conn.getresponse())
                            self.assertEqual(health["status"], "ok")
                            if tag != CURRENT:
                                self.assertEqual(health["version"], (PREVIEW if tag == TOTP else tag)[1:])
                            if tag == CURRENT:
                                digest = hashlib.sha256(self.binaries[tag].read_bytes()).hexdigest()
                                self.assertEqual(health["build_sha256"], digest)
                                self.assertEqual(health["schema_version"], version)
                            break
                        except ConnectionRefusedError:
                            time.sleep(.05)
                        finally:
                            conn.close()
                    else:
                        self.fail(f"{tag} did not start")
            finally:
                if server.poll() is None:
                    server.terminate()
                    self.assertEqual(server.wait(timeout=10), 0)
        db = sqlite3.connect(self.db)
        try:
            self.assertEqual(db.execute("PRAGMA user_version").fetchone()[0], version)
            self.assertEqual(db.execute("PRAGMA integrity_check").fetchone(), ("ok",))
            self.assertEqual(db.execute("PRAGMA foreign_key_check").fetchall(), [])
            if not hasattr(self, "cert"):
                db.executescript("""
                    INSERT INTO users(id,username,password_hash,created_at) VALUES ('u','test','',1);
                    INSERT INTO devices(id,user_id,name,last_seen_at,allow_remote_control)
                      VALUES ('d','u','Desk',1,0);
                    INSERT INTO user_port_forward_rules(id,user_id,device_id,local_port,target_port,created_at,updated_at)
                      VALUES ('rule','u','d',5353,53,1,1);
                """)
                self.cert = (self.data / "xdesk.db.tls/cert.pem").read_bytes()
            if tag == TOTP and not self.has_totp:
                db.execute("INSERT INTO user_totp VALUES ('u', 'sealed-fixture', 42, 'recovery-fixture')")
                db.commit()
                self.has_totp = True
            if self.has_totp:
                self.assertEqual(db.execute("SELECT * FROM user_totp").fetchall(),
                                 [("u", "sealed-fixture", 42, "recovery-fixture")])
            self.assertEqual(self.cert, (self.data / "xdesk.db.tls/cert.pem").read_bytes())
            self.assertEqual(db.execute("SELECT allow_remote_control FROM devices").fetchall(), [(0,)])
            self.assertEqual(db.execute("SELECT sync_rev FROM users").fetchall(), [(int(version >= 6),)])
            columns = "local_port,protocol" if version >= 6 else "local_port"
            self.assertEqual(db.execute(f"SELECT {columns} FROM user_port_forward_rules").fetchall(),
                             [(5353, "tcp") if version >= 6 else (5353,)])
        finally:
            db.close()
        print(f"{tag} schema {version}: {'rejected as expected' if reject else 'OK'}")

    def test_upgrade_and_restore(self):
        for tag, version in [(STABLE, 5), (PREVIEW, 6), (TOTP, 7)]:
            self.boot(tag, version)
            # Run the new binary against a pre-migration snapshot. The check
            # cannot open a listener or enroll a host on the operator's behalf.
            snapshot = self.root / (tag + "-inspection.db")
            with sqlite3.connect(self.db) as src, sqlite3.connect(snapshot) as dst:
                src.backup(dst)
                dst.execute("INSERT INTO devices(id,user_id,name,last_seen_at,allow_remote_control,version) VALUES ('old','u','Remote',1,1,?)",
                            ((PREVIEW if tag == TOTP else tag)[1:],))
            src.close()
            dst.close()
            before = snapshot.read_bytes()
            check = subprocess.run([self.binaries[CURRENT], "--check-upgrade", snapshot], cwd=self.root,
                                   capture_output=True, timeout=10, text=True)
            self.assertEqual(check.returncode, 2, check.stderr)
            report = json.loads(check.stdout)
            self.assertEqual((report["schema"], report["disabled"], report["at_risk"]), (version, 1, 1))
            self.assertIs(report["target_in_window"], True)
            self.assertEqual([(d["id"], d["status"], d["action"]) for d in report["hosts"]],
                             [("old", "legacy", "local_required")])
            self.assertEqual(snapshot.read_bytes(), before)
            print(f"{tag} preflight: flagged old host for local approval, disabled host excluded, database unchanged")
            backup = self.root / (tag + "-backup")
            shutil.copytree(self.data, backup)
            self.boot(CURRENT, 8)
            self.boot(CURRENT, 8)
            self.boot(tag, 8, reject=True)
            self.data.rename(self.root / (tag + "-upgraded"))
            shutil.copytree(backup, self.data)
            self.boot(tag, version)


if __name__ == "__main__":
    unittest.main()
