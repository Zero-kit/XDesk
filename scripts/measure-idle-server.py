#!/usr/bin/env python3
"""Print isolated idle-server RSS measurements as JSON. Build web/ first."""

import datetime
import hashlib
import http.client
import json
import os
from pathlib import Path
import platform
import re
import secrets
import sqlite3
import statistics
import subprocess
import tempfile
import time


SERVER = Path(__file__).resolve().parents[1] / "server"
INDEX = SERVER / "internal/webui/dist/index.html"
BUILD = ["go", "build", "-trimpath", "-ldflags=-s -w"]
WARMUP = 10
SAMPLES = 60


def system_info():
    system = platform.system()
    if system == "Darwin":
        os_version = "macOS " + platform.mac_ver()[0]
        cpu = subprocess.check_output(["sysctl", "-n", "machdep.cpu.brand_string"], text=True).strip()
    elif system == "Linux":
        os_version = "Linux " + platform.release()
        cpu = next((line.partition(":")[2].strip() for line in Path("/proc/cpuinfo").read_text().splitlines()
                    if line.startswith("model name")), platform.machine())
    else:
        raise RuntimeError("This RSS measurement requires macOS or Linux")
    return {"system": os_version, "arch": platform.machine(), "cpu": cpu,
            "go": subprocess.check_output(["go", "version"], cwd=SERVER, text=True).strip()}


def startup(proc, log, digest):
    # The OS chooses the port. Read only the bind address of our own child.
    for _ in range(200):
        if proc.poll() is not None:
            raise RuntimeError("Temporary server exited during startup")
        match = re.search(rb"listening on 127\.0\.0\.1:(\d+) ", os.pread(log.fileno(), 65536, 0))
        if match:
            break
        time.sleep(.05)
    else:
        raise RuntimeError("Timed out waiting for the temporary loopback server")
    conn = http.client.HTTPConnection("127.0.0.1", int(match[1]), timeout=5)
    try:
        conn.request("GET", "/api/health")
        health = json.load(conn.getresponse())
        if health["status"] != "ok" or health["build_sha256"] != digest:
            raise RuntimeError("Unexpected health result or binary digest")
        return {key: health[key] for key in ("version", "revision", "build_sha256", "schema_version")}
    finally:
        conn.close()


def sample(proc):
    started = datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")
    origin = time.monotonic()
    rows = []
    for second in range(1, SAMPLES + 1):
        deadline = origin + WARMUP + second
        time.sleep(max(0, deadline - time.monotonic()))
        if proc.poll() is not None:
            raise RuntimeError("Server stopped during measurement")
        rss = int(subprocess.check_output(["ps", "-o", "rss=", "-p", str(proc.pid)], text=True))
        now = time.monotonic()
        if now - deadline > .5 or rss <= 0:
            raise RuntimeError("Missed sampling deadline or invalid RSS, repeat the run")
        rows.append({"elapsed_s": round(now - origin, 3), "rss_kib": rss})
    values = [row["rss_kib"] for row in rows]
    return {"ready_utc": started, "warmup_s": WARMUP, "interval_s": 1,
            "method": "ps -o rss= -p PID, server process only, KiB; elapsed since health response",
            "count": len(values), "min_kib": min(values), "median_kib": statistics.median(values),
            "max_kib": max(values), "samples": rows}


def measure():
    info = system_info()
    if not INDEX.is_file():
        raise RuntimeError("Run npm run build in web/ before measuring")
    with tempfile.TemporaryDirectory(prefix="xdesk-idle-") as folder:
        binary = Path(folder) / "xdesk-server"
        db = Path(folder) / "idle.db"
        web_digest = hashlib.sha256(INDEX.read_bytes()).hexdigest()
        subprocess.run([*BUILD, "-o", binary, "./cmd/xdesk-server"], cwd=SERVER, check=True,
                       env={**os.environ, "CGO_ENABLED": "0", "GOFLAGS": ""})
        if hashlib.sha256(INDEX.read_bytes()).hexdigest() != web_digest:
            raise RuntimeError("Web build changed during compilation, repeat the run")
        digest = hashlib.sha256(binary.read_bytes()).hexdigest()
        env = {"XDESK_DB_PATH": str(db), "XDESK_ADDR": "127.0.0.1:0", "XDESK_DISABLE_TURN": "true",
               "XDESK_SETUP_TOKEN": secrets.token_hex(32)}
        with tempfile.TemporaryFile(dir=folder) as log, subprocess.Popen(
                [binary], cwd=folder, env=env, stdout=subprocess.DEVNULL, stderr=log) as proc:
            try:
                build = startup(proc, log, digest)
                rss = sample(proc)
            finally:
                if proc.poll() is None:
                    proc.terminate()
                    try:
                        proc.wait(timeout=12)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        raise
        if proc.returncode:
            raise RuntimeError("Temporary server did not shut down cleanly")
        conn = sqlite3.connect(db.as_uri() + "?mode=rw", uri=True)
        try:
            if conn.execute("SELECT count(*) FROM users").fetchone() != (0,):
                raise RuntimeError("Unexpected account activity")
        finally:
            conn.close()
    return {"environment": info, "build": {**build, "web_index_sha256": web_digest,
            "command": "CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' ./cmd/xdesk-server"},
            "workload": {"bind": "127.0.0.1", "database": "new SQLite", "embedded_turn": False,
                         "users": 0, "streams": 0, "requests": "one GET /api/health before warmup"},
            "rss": rss}


if __name__ == "__main__":
    print(json.dumps(measure(), indent=2, allow_nan=False))
