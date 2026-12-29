#!/usr/bin/env python3
"""Run from a standard XDesk Compose project. Only 'upgrade' and 'restore' stop it."""

import argparse
import json
import os
from pathlib import Path
import re
import shutil
import stat
import sqlite3
import subprocess
import sys
import tempfile

SERVICE = 'xdesk-server'
BASE = Path('docker-compose.yml')
STANDARD = Path('docker-compose.standard.yml')
PIN = Path('docker-compose.override.yml')
DATA = Path('data')
CONFIG = (BASE, STANDARD, PIN, Path('.env'), Path('tls'))
MARK = '# Managed by XDesk maintenance\n'


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def run(*args, capture=False):
    proc = subprocess.run(args, check=True, text=True, stdout=subprocess.PIPE if capture else None)
    return proc.stdout.strip() if capture else None


def docker(*args, **kwargs):
    return run('docker', *args, **kwargs)


def tag_version(tag):
    require(re.fullmatch(r'v(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}(?:-(?:dev|rc|alpha|beta)\.[0-9]+)?', tag, re.ASCII),
            'Expected a full XDesk release tag, such as v0.6.4')
    core, _, suffix = tag[1:].partition('-')
    parts = tuple(map(int, core.split('.')))
    require(parts > (0, 6, 4) or (parts == (0, 6, 4) and
            (not suffix or suffix.startswith('rc.') or (suffix.startswith('dev.') and int(suffix[4:]) >= 3))),
            'Target predates the upgrade inspection command')
    return tag[1:]


def build_image(source, version, image):
    config = json.loads((source / 'config/release.json').read_text())
    require(config['version'] == version, 'Source version differs from requested version')
    docker('build', '-f', source / 'server/Dockerfile', '-t', image, source)


def prepare_image(tag, method):
    version = tag_version(tag)
    image = 'xdesk-maintenance/server:' + version
    if method == 'image':
        image = 'ghcr.io/zero-kit/xdesk-server:' + version
        docker('pull', image)
    elif method == 'archive':
        build_image(Path('XDesk-' + version), version, image)
    else:
        # Use a separate worktree at the fetched commit. Leave local edits and
        # the deployment's Compose configuration untouched.
        run('git', 'fetch', '--no-tags', 'origin', 'refs/tags/' + tag)
        commit = run('git', 'rev-parse', '--verify', 'FETCH_HEAD^{commit}', capture=True)
        with tempfile.TemporaryDirectory() as tmp:
            tree = Path(tmp) / 'source'
            run('git', 'worktree', 'add', '--detach', tree, commit)
            try:
                build_image(tree, version, image)
            finally:
                run('git', 'worktree', 'remove', tree)
    image_id = docker('image', 'inspect', '--format', '{{.Id}}', image, capture=True)
    description = docker('run', '--rm', '--network', 'none', '--entrypoint', '/bin/busybox', image_id,
                         'timeout', '15', '/app/xdesk-server', '--version', capture=True)
    require(description.split()[:2] == [SERVICE, version], 'Built binary version differs from target')
    return image_id


def inspect_hosts(image_id, tag):
    # Never give a candidate container the live bind mount. Include committed
    # WAL pages, then close the standalone copy before exposing it read-only.
    with tempfile.TemporaryDirectory() as tmp:
        snapshot = Path(tmp) / 'inventory.db'
        src = sqlite3.connect((DATA / 'xdesk.db').resolve().as_uri() + '?mode=ro', uri=True)
        dst = sqlite3.connect(snapshot)
        try:
            src.backup(dst)
            dst.execute('PRAGMA journal_mode=DELETE').fetchall()
        finally:
            dst.close()
            src.close()
        snapshot.chmod(0o444)  # private 0700 parent, readable by container UID 10001
        proc = subprocess.run(['docker', 'run', '--rm', '--network', 'none', '--mount',
                               'type=bind,source=' + str(snapshot) + ',target=/tmp/inventory.db,readonly',
                               '--entrypoint', '/bin/busybox', image_id, 'timeout', '45', '/app/xdesk-server',
                               '--check-upgrade', '/tmp/inventory.db'], text=True, stdout=subprocess.PIPE)
    require(proc.returncode in (0, 2), 'Read-only host inspection failed. No changes applied.')
    report = json.loads(proc.stdout)
    require(report.get('target_in_window') is True,
            'Target has no confirmed migration window. Check its release instructions before continuing.')
    require(report['target'] == tag and (report['at_risk'] > 0) == (proc.returncode == 2),
            'Unexpected upgrade inspection result')
    print(json.dumps(report, ensure_ascii=False, indent=2), flush=True)
    return report['at_risk']


def project():
    require(BASE.is_file() and (DATA / 'xdesk.db').is_file(), 'Run from the Compose directory with data/xdesk.db')
    require(not os.environ.get('COMPOSE_FILE'), 'Custom COMPOSE_FILE requires manual maintenance')
    require(not any(p.is_symlink() for p in (*CONFIG, DATA, DATA / 'xdesk.db')), 'Use manual maintenance for symlinked deployments')
    require(not PIN.exists() or PIN.read_text().startswith(MARK), 'Existing custom Compose overrides require manual maintenance')
    container = docker('compose', '-f', BASE, 'ps', '-aq', SERVICE, capture=True)
    require(len(container.split()) == 1, 'Expected exactly one XDesk server container')
    # Request only mount, image identity and configuration paths, never the environment.
    fmt = '{{json .Mounts}}\n{{.Image}}\n{{index .Config.Labels "com.docker.compose.project.config_files"}}'
    mounts, previous, files = docker('inspect', '--format', fmt, container, capture=True).splitlines()
    require(any(m['Destination'] == '/app/data' and m['Type'] == 'bind' and
                Path(m['Source']).resolve() == DATA.resolve() for m in json.loads(mounts)),
            'Expected ./data mounted at /app/data')
    paths = [Path(p).resolve() for p in files.split(',')]
    require(paths in [[p.resolve() for p in group] for group in
                      [(BASE,), (BASE, PIN), (BASE, STANDARD), (BASE, STANDARD, PIN)]],
            'Custom Compose files require manual maintenance')
    return previous, STANDARD.resolve() in paths


def compose(standard, *args):
    files = ['-f', BASE]
    if standard:
        files += ['-f', STANDARD]
    if PIN.is_file():
        files += ['-f', PIN]
    docker('compose', *files, *args, SERVICE)


def verify_data(data):
    # Validate a private duplicate. SQLite can replay a pending WAL without
    # creating sidecars owned by the maintenance user inside the backup.
    with tempfile.TemporaryDirectory() as tmp:
        target = Path(tmp) / 'xdesk.db'
        shutil.copyfile(data / 'xdesk.db', target)
        require(target.stat().st_size > 0, 'Empty backup database')
        if (data / 'xdesk.db-wal').is_file():
            shutil.copyfile(data / 'xdesk.db-wal', Path(tmp) / 'xdesk.db-wal')
        db = sqlite3.connect(target.resolve().as_uri() + '?mode=rw', uri=True)
        try:
            require(db.execute('PRAGMA integrity_check').fetchall() == [('ok',)], 'Backup integrity check failed')
            require(not db.execute('PRAGMA foreign_key_check').fetchall(), 'Backup foreign key check failed')
            require(db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='devices'").fetchone(),
                    'Missing XDesk device table')
        finally:
            db.close()


def check_ownership(data):
    if sys.platform.startswith('linux') and os.geteuid() != 0:
        for path in (data, data / 'xdesk.db'):
            require(path.stat().st_uid == os.geteuid(),
                    'Run with permission to preserve data ownership (normally root on Linux)')


def copy_data(source, destination):
    run('cp', '-a', source, destination)
    for path in (source, *source.rglob('*')):
        original = path.lstat()
        copy = (destination / path.relative_to(source)).lstat()
        require((original.st_uid, original.st_gid, stat.S_IMODE(original.st_mode)) ==
                (copy.st_uid, copy.st_gid, stat.S_IMODE(copy.st_mode)),
                'Data ownership or permissions changed during copy')
    verify_data(destination)


def save_backup(backup, previous, standard):
    check_ownership(DATA)
    # Archive the exact running image before downtime or overwriting a tag.
    docker('image', 'save', '--output', backup / 'previous.tar', previous)
    for path in CONFIG:
        if path.exists():
            run('cp', '-a', path, backup / path)
    compose(standard, 'stop')
    try:
        copy_data(DATA, backup / DATA)
        (backup / 'snapshot.json').write_text(json.dumps({
            'root': str(Path.cwd()), 'image': previous, 'standard': standard,
        }))
    except BaseException:
        compose(standard, 'start')
        raise


def activate(image_id, standard):
    # Store a unique local tag so repeated "compose up" keeps the checked image.
    require(re.fullmatch(r'sha256:[a-f0-9]{64}', image_id), 'Invalid Docker image ID')
    tag = 'xdesk-maintenance/pinned:' + image_id[7:]
    docker('image', 'tag', image_id, tag)
    pin = {'services': {SERVICE: {'image': tag, 'pull_policy': 'never'}}}
    with tempfile.NamedTemporaryFile(mode='w', dir='.', delete=False) as tmp:
        tmp.write(MARK + json.dumps(pin) + '\n')
    Path(tmp.name).replace(PIN)
    compose(standard, 'up', '-d', '--no-build', '--pull', 'never', '--wait', '--wait-timeout', '120')


def upgrade(tag, method, prepared):
    previous, standard = project()
    image = prepare_image(tag, method)
    if inspect_hosts(image, tag) and not prepared:
        raise RuntimeError('Review every host and arrange local recovery before adding --prepared')
    backup = Path(tempfile.mkdtemp(prefix='xdesk-backup.', dir='.')).resolve()
    print('Backup:', backup, flush=True)
    save_backup(backup, previous, standard)
    print('Recovery command:', 'python3 scripts/xdesk-maintenance.py restore ' + backup.name + ' --confirm', flush=True)
    activate(image, standard)
    print('Server running at', tag, 'Check sign-in, certificates and host reconnection.')


def restore(backup):
    backup = backup.resolve()
    require(backup.parent == Path.cwd() and backup.name.startswith('xdesk-backup.'), 'Use the matching local backup directory')
    meta = json.loads((backup / 'snapshot.json').read_text())
    require(meta['root'] == str(Path.cwd()) and (backup / BASE).is_file(), 'Backup belongs to a different deployment')
    require(not PIN.exists() or PIN.read_text().startswith(MARK), 'Preserve custom overrides before restoring')
    verify_data(backup / DATA)
    docker('image', 'load', '--input', backup / 'previous.tar')
    docker('image', 'inspect', '--format', '{{.Id}}', meta['image'], capture=True)
    # Stage and verify before stopping. A failed migration may have left no running server.
    stage = Path(tempfile.mkdtemp(prefix='restore.', dir=backup))
    check_ownership(backup / DATA)
    copy_data(backup / DATA, stage / DATA)
    for path in CONFIG:
        if (backup / path).exists():
            run('cp', '-a', backup / path, stage / path)
    saved = stage / 'after-upgrade'
    saved.mkdir()
    print('Preserving replaced files in', saved, flush=True)
    compose(meta['standard'], 'stop')
    for path in (DATA, *CONFIG):
        if path.exists() or path.is_symlink():
            path.rename(saved / path)
        if (stage / path).exists():
            (stage / path).rename(path)
    activate(meta['image'], meta['standard'])


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    commands = parser.add_subparsers(dest='action', required=True)
    for action in ('check', 'upgrade'):
        item = commands.add_parser(action)
        item.add_argument('tag')
        item.add_argument('--source', choices=('git', 'archive', 'image'), required=True)
        if action == 'upgrade':
            item.add_argument('--prepared', action='store_true', help='Local recovery arranged for all listed hosts')
    recovery = commands.add_parser('restore')
    recovery.add_argument('backup', type=Path)
    recovery.add_argument('--confirm', action='store_true', required=True, help='Replace live data with the selected backup')
    args = parser.parse_args()
    if args.action == 'check':
        project()
        return 2 if inspect_hosts(prepare_image(args.tag, args.source), args.tag) else 0
    if args.action == 'upgrade':
        upgrade(args.tag, args.source, args.prepared)
    else:
        restore(args.backup)
    return 0


if __name__ == '__main__':
    try:
        sys.exit(main())
    except (OSError, RuntimeError, ValueError, KeyError, subprocess.CalledProcessError, sqlite3.Error) as exc:
        print('XDesk maintenance:', exc, file=sys.stderr)
        sys.exit(1)
