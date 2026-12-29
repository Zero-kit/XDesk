#!/usr/bin/env python3
"""Check dependencies or run the isolated XDesk Compose lifecycle on a disposable Linux host.

Run as root with --run-isolated on a dedicated Linux runner with a local Docker daemon.
Two images from the same working tree get distinct labels, so this checks real container
replacement and snapshot recovery. Historical migrations use test-server-upgrade.py.
All application data is synthetic. No physical hosts are enrolled.
"""

import argparse
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
SERVICE = "xdesk-server"
TOOL = ROOT / "scripts/xdesk-maintenance.py"
LABEL = "org.xdesk.compose-test"


def require(ok, detail):
    if not ok:
        raise RuntimeError(detail)


def copy_sources(target):
    # Only copy build inputs. In particular, never use a live deployment as the
    # context or copy any local data, certificates, .env files or credentials.
    files = [".dockerignore", "docker-compose.yml", "config/release.json",
             "config/release-history.json", "server/Dockerfile", "server/go.mod",
             "server/go.sum", "server/internal/messages/catalog.json",
             "web/package.json", "web/package-lock.json", "web/index.html",
             "web/tsconfig.json", "web/vite.config.ts", "web/tailwind.config.js",
             "web/postcss.config.js"]
    for directory, suffixes in [
        ("server", {".go", ".sql", ".s", ".h", ".c", ".m", ".py", ".png"}),
        ("web/src", {".ts", ".tsx", ".css", ".json", ".svg", ".png"}),
        ("web/public", {".js", ".png"}),
    ]:
        for path in (ROOT / directory).rglob("*"):
            if path.suffix in suffixes and path.is_file():
                files.append(path.relative_to(ROOT))
    for name in files:
        source = ROOT / name
        require(not source.is_symlink() and ROOT in source.resolve().parents, f"Unexpected link in {name}")
        dest = target / name
        dest.parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(source, dest)


def api(port, path, body=None, token=None):
    conn = http.client.HTTPConnection("127.0.0.1", port, timeout=10)
    try:
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = "Bearer " + token
        conn.request("POST" if body is not None else "GET", "/api/" + path,
                     None if body is None else json.dumps(body), headers)
        response = conn.getresponse()
        require(response.status == 200, f"{path} returned HTTP {response.status}")
        return json.load(response)
    finally:
        conn.close()


def exercise(work, env, version):
    project = env["COMPOSE_PROJECT_NAME"]
    archive = work / ("XDesk-" + version)
    copy_sources(archive)
    # Both image IDs (including their maintenance aliases) are unique to this run.
    with (archive / "server/Dockerfile").open("a") as output:
        output.write(f'\nLABEL {LABEL}="{project}"\n')
    data = work / "data"
    data.mkdir(mode=0o750)
    os.chown(data, 10001, 10001)

    def run(*args, capture=False, expected=0):
        result = subprocess.run(args, env=env, cwd=work, text=True,
                                stdout=subprocess.PIPE if capture else None)
        require(result.returncode == expected, f"{args[0]} {args[1]} exited {result.returncode}, expected {expected}")
        return result.stdout.strip() if capture else None

    def compose(*args, capture=False):
        return run("docker", "compose", "-f", "docker-compose.yml", *args, capture=capture)

    def inspect(stage):
        container = compose("ps", "-q", SERVICE, capture=True)
        require(len(container.split()) == 1, f"{stage} expected one running container")
        image, state = run("docker", "inspect", "--format", "{{.Image}} {{.State.Health.Status}}",
                           container, capture=True).split()
        require(state == "healthy", f"{stage} container is {state}")
        address = compose("port", SERVICE, "8080", capture=True)
        require(address.startswith("127.0.0.1:"), f"Unexpected binding {address}")
        port = int(address.split(":")[1])
        health = api(port, "health")
        require(health["status"] == "ok" and health["version"] == version, f"{stage} unexpected health response")
        print(f"{stage} {image} version {version} schema {health['schema_version']} healthy", flush=True)
        return image, port

    def check_devices(port, expected):
        token = api(port, "auth/login", login)["token"]
        devices = api(port, "devices", token=token)["devices"]
        require({d["id"] for d in devices} == expected, "Unexpected device inventory")
        return token

    # Resolve the checked-in minimal configuration in the clean copy, then
    # isolate its name, port, restart policy and bind mount before starting it.
    model = json.loads(run("docker", "compose", "-f", archive / "docker-compose.yml",
                           "config", "--format", "json", capture=True))
    service = model["services"][SERVICE]
    require([(p["target"], p["protocol"]) for p in service["ports"]] == [(8080, "tcp")]
            and service["environment"].get("XDESK_DISABLE_TURN") == "true",
            "Default Compose must publish only TCP and disable embedded TURN")
    service.pop("container_name", None)
    service.pop("networks", None)
    service["image"] = project + ":initial"
    service["build"]["labels"] = {"org.xdesk.test-stage": "initial"}
    service["restart"] = "no"
    service["ports"] = ["127.0.0.1::8080/tcp"]
    service["volumes"] = ["./data:/app/data"]
    service["environment"]["XDESK_SETUP_TOKEN"] = "${XDESK_SETUP_TOKEN:?required}"
    (work / "docker-compose.yml").write_text(json.dumps({"services": {SERVICE: service}}))
    login = {"username": "fixture", "password": secrets.token_hex(16)}
    try:
        compose("up", "--build", "--pull", "never", "-d", "--wait", "--wait-timeout", "120", SERVICE)
        original, port = inspect("initial")
        cert = (data / "xdesk.db.tls/cert.pem").read_bytes()
        token = api(port, "auth/register", {**login, "setup_token": env["XDESK_SETUP_TOKEN"]})["token"]
        api(port, "devices/register", {"id": "before", "version": "0.6.3", "allow_remote_control": True}, token)
        args = ("v" + version, "--source", "archive")
        run(sys.executable, TOOL, "check", *args, expected=2)
        require(inspect("preflight")[0] == original, "Preflight replaced the server")
        run(sys.executable, TOOL, "upgrade", *args, "--prepared")
        candidate, port = inspect("upgraded")
        require(candidate != original, "The candidate image was not activated")
        token = check_devices(port, {"before"})
        api(port, "devices/register", {"id": "after", "allow_remote_control": False}, token)
        check_devices(port, {"before", "after"})
        backup, = work.glob("xdesk-backup.*")
        run(sys.executable, TOOL, "restore", backup, "--confirm")
        restored, port = inspect("restored")
        require(restored == original, "The previous image was not restored")
        check_devices(port, {"before"})
        require((data / "xdesk.db.tls/cert.pem").read_bytes() == cert, "Certificate changed")
        require(any(backup.glob("restore.*/after-upgrade/data/xdesk.db")), "Missing preserved upgraded database")
        print("Verified backup recovery, original image, certificate, login and device inventory.")
    except BaseException:
        # Avoid raw startup logs and environment dumps even on test failures.
        subprocess.run(["docker", "compose", "-f", "docker-compose.yml", "ps", "-a"],
                       cwd=work, env=env, check=False)
        raise
    finally:
        compose("down", "--volumes", "--timeout", "15")
        tags = run("docker", "image", "ls", "--filter", f"label={LABEL}={project}",
                   "--format", "{{.Repository}}:{{.Tag}}", capture=True)
        for tag in set(tags.splitlines()):
            if tag in {project + ":initial", "xdesk-maintenance/server:" + version} or tag.startswith("xdesk-maintenance/pinned:"):
                run("docker", "image", "rm", tag)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--run-isolated", action="store_true", help="build and run on a dedicated disposable Docker host")
    args = parser.parse_args()
    require(shutil.which("docker"), "Docker CLI missing. Compose lifecycle has not run.")
    require(sys.platform == "linux" and os.geteuid() == 0, "Requires root on an isolated Linux host for UID 10001 backups")
    env = {key: value for key, value in os.environ.items()
           if not key.startswith(("XDESK_", "COMPOSE_", "DOCKER_", "BUILDX_", "BUILDKIT_"))}
    env.update(DOCKER_HOST="unix:///var/run/docker.sock", COMPOSE_PROJECT_NAME="xdesk-test-" + secrets.token_hex(8),
               XDESK_SETUP_TOKEN=secrets.token_hex(24))
    with tempfile.TemporaryDirectory(prefix="xdesk-compose-", dir="/tmp") as tmp:
        work = Path(tmp).resolve()
        env["TMPDIR"] = str(work)
        def probe(*args):
            return subprocess.check_output(["docker", *args], cwd=work, env=env, text=True).strip()
        print("Compose", probe("compose", "version", "--short"))
        if not args.run_isolated:
            print("Dependency check only. Use --run-isolated on a dedicated Docker host.")
            return
        project = env["COMPOSE_PROJECT_NAME"]
        version = json.loads((ROOT / "config/release.json").read_text())["version"]
        require(re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+(?:-[a-z]+\.[0-9]+)?", version), "Unexpected version")
        for resource in ("container", "network", "volume"):
            flags = ["-aq"] if resource == "container" else ["-q"]
            require(not probe(resource, "ls", *flags, "--filter", f"label=com.docker.compose.project={project}"),
                    f"Found a conflicting {resource} for project {project}")
        for tag in (project + ":initial", "xdesk-maintenance/server:" + version):
            require(not probe("image", "ls", "-q", tag), f"Use a dedicated runner without an existing {tag} image")
        exercise(work, env, version)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, OSError, subprocess.CalledProcessError, ValueError, KeyError, http.client.HTTPException) as exc:
        sys.exit(f"Compose lifecycle: {exc}")
