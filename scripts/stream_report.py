#!/usr/bin/env python3
"""Validate and summarize a single dual-device streaming configuration."""

import argparse
import json
import math
import statistics
from pathlib import Path


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def number(value):
    return type(value) in (float, int) and math.isfinite(value) and value >= 0


def distribution(values):
    return {"n": len(values), "median": statistics.median(values),
            "p95": sorted(values)[math.ceil(.95 * len(values)) - 1]}


def summarize(data):
    config = data["config"]
    for field in ("host", "viewer", "version", "path", "network", "scene", "codec", "mode"):
        require(isinstance(config[field], str) and config[field].strip(), field)
    require(config["host"].strip() != config["viewer"].strip(), "use distinct device IDs")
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


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("record", type=Path)
    args = parser.parse_args()
    try:
        print(json.dumps(summarize(json.loads(args.record.read_text(encoding="utf-8"))),
                         ensure_ascii=False, indent=2, allow_nan=False))
    except (OSError, KeyError, TypeError, ValueError, OverflowError) as exc:
        parser.error(str(exc))
