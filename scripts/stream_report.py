#!/usr/bin/env python3
"""Summarize a stream record or check a set of dual-device reliability measurements."""

import argparse
import hashlib
import json
import math
import statistics
from pathlib import Path


RECONNECT_TIMEOUT_MS = 30_000
RECOVERY_ATTEMPTS = {"reboot_ms": 20, "offline_ms": 1, "switch_ms": 1, "wake_ms": 1}
RELIABILITY_KINDS = ("connections", "recovery", "soak")


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def unique_fields(pairs):
    # A second "reconnect_ms" must never overwrite the original attempts.
    record = dict(pairs)
    require(len(record) == len(pairs), "duplicate JSON field")
    return record


def number(value):
    return type(value) in (float, int) and math.isfinite(value) and value >= 0


def distribution(values):
    return {"n": len(values), "median": statistics.median(values),
            "p95": sorted(values)[math.ceil(.95 * len(values)) - 1]}


def summarize_soak(record):
    # One continuous run, including a baseline at minute zero. A gap is not zero usage.
    rows = record["minutes"]
    require(isinstance(rows, list) and len(rows) >= 121, "need minute 0 through 120")
    metrics = ("host_rss_mib", "host_vram_mib", "viewer_rss_mib", "viewer_vram_mib")
    for i, row in enumerate(rows):
        require(isinstance(row, dict) and type(row["minute"]) is int and row["minute"] == i,
                f"missing or duplicate minute {i}")
        require(all(number(row[k]) for k in metrics), f"minute {i}: memory")
        require(type(row["disconnects"]) is int and row["disconnects"] >= 0,
                f"minute {i}: disconnects")
        require(number(row["av_drift_ms"]), f"minute {i}: absolute audio/video drift")
    summary = {"duration_minutes": len(rows) - 1,
               "unexpected_disconnects": sum(row["disconnects"] for row in rows),
               "peak_av_drift_ms": max(row["av_drift_ms"] for row in rows)}
    for key in metrics:
        values = [row[key] for row in rows]
        summary[key] = {"start": values[0], "end": values[-1], "peak": max(values),
                        "change": values[-1] - values[0]}
    return summary


def summarize_attempts(attempts, key, minimum=0):
    require(isinstance(attempts, list) and len(attempts) >= minimum, f"need {minimum} attempts: {key}")
    times = []
    timeouts = 0
    for i, value in enumerate(attempts, 1):
        # Older records use null for every failure, including possible timeouts.
        if value is None or value == "failed":
            continue
        if value == "timeout":
            timeouts += 1
            continue
        require(number(value), f"{key}: attempt {i}")
        if key == "reconnect_ms" and value >= RECONNECT_TIMEOUT_MS:
            timeouts += 1
        else:
            times.append(value)
    return {"attempts": len(attempts), "failures": len(attempts) - len(times),
            "timeouts": timeouts, "unclassified_failures": attempts.count(None),
            "success_rate": len(times) / len(attempts) if attempts else None,
            "successful_ms": distribution(times) if times else None}


def summarize_connections(record):
    return {key: summarize_attempts(record[key], key, 20) for key in ("first_ms", "reconnect_ms")}


def verdict(failed, pending):
    return {"status": "failed" if failed else "incomplete" if pending else "thresholds_met",
            "failed": failed, "pending": pending}


def evaluate(kind, summary):
    """Numerical checks only. A short or ambiguous run cannot establish compliance."""
    failed, pending = [], []
    if kind == "connections":
        for key in ("first_ms", "reconnect_ms"):
            row = summary[key]
            if row["attempts"] < 100:
                pending.append(key + ".need_100_attempts")
            if row["success_rate"] < .99:
                failed.append(key + ".success_rate_below_99_percent")
        reconnect = summary["reconnect_ms"]
        if reconnect["timeouts"]:
            failed.append("reconnect_ms.timeout")
        if reconnect["unclassified_failures"]:
            pending.append("reconnect_ms.unknown_failure_type")
        latency = reconnect["successful_ms"]
        if latency is None:
            pending.append("reconnect_ms.no_latency_samples")
        elif latency["p95"] > 2000:
            failed.append("reconnect_ms.p95_above_2000_ms")
    elif kind == "recovery":
        for key, minimum in RECOVERY_ATTEMPTS.items():
            if summary[key]["attempts"] < minimum:
                pending.append(f"{key}.need_{minimum}_attempts")
            if summary[key]["failures"]:
                failed.append(key + ".recovery_failed")
    elif kind == "soak":
        if summary["duration_minutes"] < 480:
            pending.append("soak.need_480_minutes")
        if summary["unexpected_disconnects"]:
            failed.append("soak.unexpected_disconnect")
    return verdict(failed, pending)


def summarize(data):
    config = data["config"]
    for field in ("host", "viewer", "version", "path", "network", "scene", "codec", "mode"):
        require(isinstance(config[field], str) and config[field].strip(), field)
    require(config["host"].strip() != config["viewer"].strip(), "use distinct device IDs")
    kind = data.get("kind", "stream")
    if kind in RELIABILITY_KINDS:
        if kind == "connections":
            summary = summarize_connections(data)
            summary["reconnect_ms"]["timeout_ms"] = RECONNECT_TIMEOUT_MS
        elif kind == "soak":
            summary = summarize_soak(data)
        else:
            summary = {key: summarize_attempts(data.get(key, []), key) for key in RECOVERY_ATTEMPTS}
        return {"config": config, kind: summary, "numeric_check": evaluate(kind, summary)}
    require(kind == "stream", "unknown record kind")
    fps = config["camera_fps"]
    require(number(fps) and fps > 0, "camera_fps")
    runs = data["sessions"]
    require(isinstance(runs, list) and len(runs) >= 3, "need 3 sessions")
    results = {}
    for run in runs:
        key = run["id"]
        require(isinstance(key, str) and key.strip() and key.strip() not in results, "session ID")
        require(run["path"] == config["path"], "split by actual transport")
        rows = run["samples"]
        require(isinstance(rows, list) and len(rows) >= 60, "need 60 seconds")
        for i, row in enumerate(rows, 1):
            require(isinstance(row, list) and len(row) == 4 and row[0] == i
                    and all(map(number, row)), f"{key}: second {i}")
        result = {"seconds": len(rows), "rtt_ms": distribution([r[1] for r in rows]),
                  "mean_display_fps": statistics.mean(r[2] for r in rows),
                  "mean_video_mbps": statistics.mean(r[3] for r in rows) / 1000}
        for name in ("glass", "input"):
            pairs = run[name]
            require(isinstance(pairs, list) and len(pairs) >= 30, f"{key}: need 30 {name} events")
            delays = []
            last = -1
            for start, end in pairs:
                require(type(start) is int and type(end) is int and last < start <= end,
                        f"{key}: invalid {name} frame pair")
                delays.append((end - start) * 1000 / fps)
                last = start
            result[name + "_ms"] = distribution(delays)
        results[key.strip()] = result
    return {"config": config, "sessions": results}


def check_reliability(paths):
    records = {}
    setup = None
    pending = []
    failed = []
    for path in paths:
        raw = path.read_bytes()
        data = json.loads(raw.decode("utf-8"), object_pairs_hook=unique_fields)
        require(isinstance(data, dict) and data.get("kind") in RELIABILITY_KINDS,
                f"{path}: expected connections, recovery or soak")
        kind = data["kind"]
        require(kind not in records, f"duplicate record: {kind}")
        report = summarize(data)
        config = report["config"]
        identity = tuple(config[k].strip() for k in ("host", "viewer", "version"))
        require(setup is None or setup == identity, "use the same devices and version for all records")
        setup = identity
        report["record_sha256"] = hashlib.sha256(raw).hexdigest()
        report["source"] = data.get("source")
        report["evidence"] = data.get("evidence")
        if report["source"] != "physical":
            pending.append(kind + ".physical_measurements_required")
        if not isinstance(report["evidence"], str) or not report["evidence"].strip():
            pending.append(kind + ".evidence_reference_required")
        if kind == "connections" and config.get("network_scope") != "lan":
            pending.append("connections.lan_required")
        failed.extend(report["numeric_check"]["failed"])
        pending.extend(report["numeric_check"]["pending"])
        records[kind] = report
    pending.extend(kind + ".missing" for kind in RELIABILITY_KINDS if kind not in records)
    return {**verdict(failed, pending), "manual_review_required": True, "records": records}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true",
                        help="require connections, recovery and soak evidence together; exit 1 for failed or incomplete checks")
    parser.add_argument("record", type=Path, nargs="+")
    args = parser.parse_args()
    try:
        if args.check:
            result = check_reliability(args.record)
        else:
            require(len(args.record) == 1, "use --check for multiple records")
            result = summarize(json.loads(args.record[0].read_text(encoding="utf-8"),
                                          object_pairs_hook=unique_fields))
        print(json.dumps(result, ensure_ascii=False, indent=2, allow_nan=False))
        return 1 if args.check and result["status"] != "thresholds_met" else 0
    except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
        parser.error(str(exc))


if __name__ == "__main__":
    raise SystemExit(main())
