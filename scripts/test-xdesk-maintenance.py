"""Exercise backup, pinning and recovery with real SQLite and a simulated Docker CLI."""
import contextlib
import importlib.util
import io
import json
import os
from pathlib import Path
import sqlite3
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location('maintenance', Path(__file__).with_name('xdesk-maintenance.py'))
ops = importlib.util.module_from_spec(spec)
spec.loader.exec_module(ops)
OLD = 'sha256:' + 'a' * 64
NEW = 'sha256:' + 'b' * 64


class Maintenance(unittest.TestCase):
    def setUp(self):
        home = tempfile.TemporaryDirectory()
        self.addCleanup(home.cleanup)
        self.addCleanup(os.chdir, Path.cwd())
        os.chdir(home.name)
        self.enterContext(patch.dict(os.environ))
        os.environ.pop('COMPOSE_FILE', None)
        ops.DATA.mkdir()
        self.db = ops.DATA / 'xdesk.db'
        db = sqlite3.connect(self.db)
        db.executescript('PRAGMA user_version=5; CREATE TABLE devices (id TEXT PRIMARY KEY);')
        db.close()
        (ops.DATA / 'xdesk.db.tls').mkdir()
        (ops.DATA / 'xdesk.db.tls/cert.pem').write_text('old cert')
        Path('.env').write_text('XDESK_PORT=8080')
        ops.BASE.write_text('services: {}')
        self.calls = []
        self.enterContext(patch.object(ops, 'docker', self.fake))
        self.enterContext(contextlib.redirect_stdout(io.StringIO()))

    def fake(self, *args, **kwargs):
        self.calls.append(args)
        if 'ps' in args:
            return 'container'
        if args[0] == 'inspect':
            mounts = [{'Source': str(ops.DATA.resolve()), 'Type': 'bind', 'Destination': '/app/data'}]
            return json.dumps(mounts) + '\n' + OLD + '\n' + str(ops.BASE.resolve())
        if args[:2] == ('image', 'save'):
            Path(args[3]).write_text(args[4])
        if args[:2] == ('image', 'inspect'):
            return NEW
        if args[0] == 'run':
            return 'xdesk-server 0.6.4 revision=fixture'

    def test_restore_preserves_both_snapshots(self):
        with patch.object(ops, 'inspect_hosts', return_value=1):
            ops.upgrade('v0.6.4', 'image', True)
        self.assertIn(('pull', 'ghcr.io/zero-kit/xdesk-server:0.6.4'), self.calls)
        self.assertIn(NEW[7:], ops.PIN.read_text())
        self.assertIn('--no-build', self.calls[-1])
        self.assertIn('--wait', self.calls[-1])
        backup, = Path().glob('xdesk-backup.*')
        self.assertEqual((backup / 'previous.tar').read_text(), OLD)
        self.assertEqual(backup.stat().st_mode & 0o077, 0)
        self.db.write_bytes(b'failed migration')
        Path('.env').write_text('XDESK_PORT=8888')
        (ops.DATA / 'xdesk.db.tls/cert.pem').write_text('new cert')
        ops.restore(backup)
        self.assertIn(OLD[7:], ops.PIN.read_text())
        self.assertEqual(Path('.env').read_text(), 'XDESK_PORT=8080')
        self.assertEqual((ops.DATA / 'xdesk.db.tls/cert.pem').read_text(), 'old cert')
        self.assertEqual(self.db.read_bytes(), (backup / self.db).read_bytes())
        after, = backup.glob('restore.*/after-upgrade/data/xdesk.db')
        self.assertEqual(after.read_bytes(), b'failed migration')

    def test_stop_requires_matching_target_and_recovery(self):
        for tag in ('v0.6.3', 'v0.6.4-dev.2', 'main','v0.6','v1.0.0;echo','v0.6.4/changed','v0.6.4\n'):
            with self.assertRaises(RuntimeError):
                ops.prepare_image(tag, 'image')
        with self.assertRaisesRegex(RuntimeError, 'binary version'):
            ops.upgrade('v1.0.0','image',True)
        with patch.object(ops,'inspect_hosts',return_value=1), self.assertRaisesRegex(RuntimeError,'local recovery'):
            ops.upgrade('v0.6.4','image',False)
        ops.PIN.write_text('services: {}')
        with self.assertRaisesRegex(RuntimeError,'custom Compose'):
            ops.upgrade('v0.6.4','image',True)
        self.assertFalse(any('stop' in call for call in self.calls))
        self.assertFalse(list(Path().glob('xdesk-backup.*')))

    def test_git_checkout_is_separate_and_archive_must_match(self):
        with patch.object(ops, 'run', return_value='commit') as run, patch.object(ops,'build_image') as build:
            ops.prepare_image('v0.6.4','git')
            self.assertEqual(run.call_args_list[0].args[-1], 'refs/tags/v0.6.4')
            self.assertNotEqual(build.call_args.args[0].resolve(), Path.cwd())
            self.assertEqual(build.call_args.args[1], '0.6.4')
        source = Path('XDesk-0.6.4/config')
        source.mkdir(parents=True)
        (source / 'release.json').write_text('{"version":"0.6.3"}')
        with self.assertRaisesRegex(RuntimeError, 'Source version differs'):
            ops.prepare_image('v0.6.4','archive')
        self.assertFalse(any('build' in call for call in self.calls))

    def test_failed_backup_returns_to_running_container(self):
        backup = Path('xdesk-backup.test')
        backup.mkdir()
        with patch.object(ops,'verify_data',side_effect=RuntimeError('invalid backup')), self.assertRaises(RuntimeError):
            ops.save_backup(backup,OLD,False)
        self.assertIn('start',self.calls[-1])
        self.assertFalse((backup / 'snapshot.json').exists())
        self.assertFalse(ops.PIN.exists())

    def test_refuse_corrupt_backup_before_stop(self):
        backup=Path('xdesk-backup.test')
        backup.mkdir()
        ops.save_backup(backup, OLD, True)
        self.calls.clear()
        (backup / self.db).write_bytes(b'corrupt')
        with self.assertRaises(sqlite3.DatabaseError):
            ops.restore(backup)
        self.assertEqual(self.calls, [])
        ops.verify_data(ops.DATA)

    def test_check_reads_snapshot_with_target_binary(self):
        check = {'target':'v0.6.4','at_risk':1,'target_in_window':True}
        with patch('subprocess.run',return_value=subprocess.CompletedProcess([],2,json.dumps(check))) as run:
            self.assertEqual(ops.inspect_hosts(NEW, 'v0.6.4'),1)
            args = run.call_args.args[0]
            self.assertIn('readonly',args[args.index('--mount')+1])
            self.assertIn('--check-upgrade',args)
            with self.assertRaises(RuntimeError):
                ops.inspect_hosts(NEW, 'v0.6.5')
            for window in ({}, {'target_in_window': False}, {'target_in_window': 'true'}):
                report = {'target': 'v0.6.4', 'at_risk': 0, **window}
                run.return_value = subprocess.CompletedProcess([], 0, json.dumps(report))
                with self.assertRaisesRegex(RuntimeError, 'migration window'):
                    ops.inspect_hosts(NEW, 'v0.6.4')

    def test_preflight_isolates_committed_wal_from_live_writer(self):
        writer = self.enterContext(contextlib.closing(sqlite3.connect(self.db)))
        self.assertEqual(writer.execute('PRAGMA journal_mode=WAL').fetchone(), ('wal',))
        writer.execute('PRAGMA wal_autocheckpoint=0')
        writer.execute('PRAGMA wal_checkpoint(TRUNCATE)').fetchall()
        baseline = self.db.read_bytes()
        writer.execute("INSERT INTO devices VALUES ('committed')")
        writer.commit()
        wal = Path(str(self.db) + '-wal')
        self.assertGreater(wal.stat().st_size, 0)
        self.assertEqual(self.db.read_bytes(), baseline, 'Fixture already checkpointed')
        writer.execute("INSERT INTO devices VALUES ('in-flight')")
        wal_bytes = wal.read_bytes()
        mounts = []

        def inspect_mount(args, **kwargs):
            mount = args[args.index('--mount') + 1]
            self.assertTrue(mount.startswith('type=bind,source='))
            self.assertTrue(mount.endswith(',target=/tmp/inventory.db,readonly'))
            snapshot = Path(mount.split('source=', 1)[1].rsplit(',target=', 1)[0])
            mounts.append(snapshot)
            self.assertFalse(snapshot.samefile(self.db))
            self.assertEqual(snapshot.parent.stat().st_mode & 0o777, 0o700)
            self.assertEqual(snapshot.stat().st_mode & 0o777, 0o444)
            # Docker exposes only the named file. Some SQLite builds leave a
            # stale -shm after switching modes, so reproduce the mount exactly.
            isolated = Path.cwd() / 'mounted.db'
            isolated.write_bytes(snapshot.read_bytes())
            isolated.chmod(0o444)
            uri = isolated.as_uri() + '?mode=ro'
            with contextlib.closing(sqlite3.connect(uri, uri=True)) as copy:
                self.assertEqual(copy.execute('PRAGMA journal_mode').fetchone(), ('delete',))
                self.assertEqual(copy.execute('PRAGMA integrity_check').fetchall(), [('ok',)])
                self.assertEqual(copy.execute('SELECT id FROM devices').fetchall(), [('committed',)])
                with self.assertRaises(sqlite3.OperationalError):
                    copy.execute("INSERT INTO devices VALUES ('unwanted')")
            self.assertEqual(list(Path.cwd().glob('mounted.db*')), [isolated])
            return subprocess.CompletedProcess(args, 2, json.dumps({'target': 'v0.6.4', 'at_risk': 1, 'target_in_window': True}))

        with patch('subprocess.run', side_effect=inspect_mount):
            self.assertEqual(ops.inspect_hosts(NEW, 'v0.6.4'), 1)
        self.assertEqual(len(mounts), 1)
        self.assertFalse(mounts[0].parent.exists())
        self.assertEqual(self.db.read_bytes(), baseline)
        self.assertEqual(wal.read_bytes(), wal_bytes)
        self.assertTrue(writer.in_transaction)
        writer.commit()
        writer.execute("INSERT INTO devices VALUES ('after')")
        writer.commit()
        self.assertEqual(writer.execute('PRAGMA journal_mode').fetchone(), ('wal',))
        self.assertEqual(writer.execute('PRAGMA integrity_check').fetchall(), [('ok',)])
        self.assertEqual(writer.execute('SELECT id FROM devices ORDER BY id').fetchall(),
                         [('after',), ('committed',), ('in-flight',)])


if __name__ == '__main__':
    unittest.main()
