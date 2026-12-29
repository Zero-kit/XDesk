"""Synthetic fixtures only. These values are never published as measurements."""
import copy
import hashlib
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

from stream_report import check_reliability, summarize


class ReportTest(unittest.TestCase):
    def setUp(self):
        config = dict(host="a", viewer="b", version="test", path="lan", network="test",
                      scene="test", codec="test", mode="test", camera_fps=200)
        run = dict(path="lan", glass=[[i, i + 2] for i in range(30)],
                   input=[[i, i * 2] for i in range(30)],
                   samples=[[i, 2, 60, 1250] for i in range(1, 61)])
        self.data = dict(config=config, sessions=[dict(copy.deepcopy(run), id=str(i)) for i in range(3)])

    def test_units_and_nearest_rank(self):
        result = summarize(self.data)["sessions"]["0"]
        self.assertEqual(result["glass_ms"]["median"], 10)
        self.assertEqual(result["input_ms"]["p95"], 140)
        self.assertEqual(result["mean_video_mbps"], 1.25)

    def test_soak_requires_continuous_samples_and_counts_every_disconnect(self):
        rows = [dict(minute=i, host_rss_mib=100+i, host_vram_mib=130-i,
                     viewer_rss_mib=20, viewer_vram_mib=80, disconnects=int(i == 80),
                     av_drift_ms=2) for i in range(121)]
        record = dict(kind="soak", config=self.data["config"], minutes=rows)
        result = summarize(record)["soak"]
        self.assertEqual(result["unexpected_disconnects"], 1)
        self.assertEqual(result["host_vram_mib"]["change"], -120)
        self.assertEqual(result["host_rss_mib"]["peak"], 220)
        for bad in (rows[:-1], rows[:30] + [rows[31]] + rows[31:],
                    [dict(rows[0], disconnects=True)] + rows[1:],
                    [dict(rows[0], host_rss_mib=None)] + rows[1:]):
            with self.assertRaises(ValueError):
                summarize(dict(record, minutes=bad))

    def test_connection_failures_stay_in_denominator(self):
        record = dict(kind="connections", config=self.data["config"],
                      first_ms=[100] * 19 + [None], reconnect_ms=list(range(1, 21)))
        result = summarize(record)["connections"]
        self.assertEqual(result["first_ms"]["success_rate"], .95)
        self.assertEqual(result["reconnect_ms"]["successful_ms"]["p95"], 19)
        record["first_ms"] = [None] * 20
        self.assertIsNone(summarize(record)["connections"]["first_ms"]["successful_ms"])
        with self.assertRaises(ValueError):
            summarize(dict(record, reconnect_ms=[1] * 19))

    def test_invalid_records(self):
        for change in (dict(id="1"), dict(path="turn"), dict(input=[]), dict(samples=[]),
                       dict(glass=[[0, 1]] * 30), dict(input=[[0, -1]] * 30)):
            data = copy.deepcopy(self.data)
            data["sessions"][0].update(change)
            with self.assertRaises(ValueError):
                summarize(data)
        self.data["sessions"][0]["samples"][4][1] = float("nan")
        with self.assertRaises(ValueError):
            summarize(self.data)
        self.data["sessions"].pop(0)
        with self.assertRaises(ValueError):
            summarize(self.data)


class ReliabilityTest(unittest.TestCase):
    def setUp(self):
        config = dict(host="a", viewer="b", version="test", path="lan", network="test",
                      network_scope="lan", scene="test", codec="test", mode="test")
        # Exercise the declaration contract using disposable, synthetic records.
        base = dict(config=config, source="physical", evidence="fixture-only")
        self.connections = dict(base, kind="connections", first_ms=[1000] * 100,
                                reconnect_ms=[2000] * 100)
        self.recovery = dict(base, kind="recovery", reboot_ms=[120000] * 20,
                             offline_ms=[1000], switch_ms=[2000], wake_ms=[3000])
        self.soak = dict(base, kind="soak", minutes=[
            dict(minute=i, host_rss_mib=100, host_vram_mib=150, viewer_rss_mib=20,
                 viewer_vram_mib=80, disconnects=0, av_drift_ms=2) for i in range(481)])

    def test_one_fast_reconnect_does_not_hide_19_failures(self):
        record = dict(self.connections, first_ms=[100] * 20, reconnect_ms=[None] * 19 + [200])
        result = summarize(record)
        row = result["connections"]["reconnect_ms"]
        self.assertEqual(row["success_rate"], .05)
        self.assertEqual(row["failures"], 19)
        self.assertEqual(row["successful_ms"]["p95"], 200)
        self.assertEqual(result["numeric_check"]["status"], "failed")
        self.assertIn("reconnect_ms.success_rate_below_99_percent", result["numeric_check"]["failed"])
        record["reconnect_ms"] = [None] * 100
        result = summarize(record)
        self.assertIsNone(result["connections"]["reconnect_ms"]["successful_ms"])
        self.assertEqual(result["numeric_check"]["status"], "failed")

    def test_connection_limits_include_samples_success_latency_and_timeouts(self):
        for key in ("first_ms", "reconnect_ms"):
            for values, status in [
                ([100] * 99, "incomplete"),
                ([100] * 99 + ["failed"], "thresholds_met"),
                ([100] * 98 + ["failed"] * 2, "failed"),
            ]:
                with self.subTest(key=key, status=status):
                    record = dict(self.connections, **{key: values})
                    self.assertEqual(summarize(record)["numeric_check"]["status"], status)
        for tail, status in [([2001] * 5, "thresholds_met"), ([2001] * 6, "failed"),
                             ([29999], "thresholds_met"), ([30000], "failed"),
                             (["timeout"], "failed"), ([None], "incomplete")]:
            with self.subTest(tail=tail):
                result = summarize(dict(self.connections, reconnect_ms=[2000] * (100 - len(tail)) + tail))
                self.assertEqual(result["numeric_check"]["status"], status)
                row = result["connections"]["reconnect_ms"]
                if tail[0] in (30000, "timeout"):
                    self.assertEqual((row["timeouts"], row["failures"], row["success_rate"]), (1, 1, .99))
                    self.assertIn("reconnect_ms.timeout", result["numeric_check"]["failed"])
                if tail[0] is None:
                    self.assertEqual(row["unclassified_failures"], 1)
        for bad in (-1, True, float("nan"), "200", {}, []):
            with self.assertRaises(ValueError):
                summarize(dict(self.connections, reconnect_ms=[5] * 99 + [bad]))

    def test_recovery_requires_20_unbroken_reboots_and_all_network_cases(self):
        self.assertEqual(summarize(self.recovery)["numeric_check"]["status"], "thresholds_met")
        for key in ("reboot_ms", "offline_ms", "switch_ms", "wake_ms"):
            record = self.recovery.copy()
            record.pop(key)
            self.assertEqual(summarize(record)["numeric_check"]["status"], "incomplete")
            record[key] = ["failed"] + self.recovery[key]
            self.assertEqual(summarize(record)["numeric_check"]["status"], "failed")
        self.recovery["reboot_ms"].pop()
        self.assertEqual(summarize(self.recovery)["numeric_check"]["status"], "incomplete")

    def test_soak_includes_minute_zero_and_last_minute(self):
        rows = self.soak["minutes"]
        for duration in (120, 479):
            short = summarize(dict(self.soak, minutes=rows[:duration + 1]))
            self.assertEqual(short["numeric_check"]["status"], "incomplete")
        self.assertEqual(summarize(self.soak)["numeric_check"]["status"], "thresholds_met")
        rows[-1]["disconnects"] = 1
        self.assertEqual(summarize(self.soak)["numeric_check"]["status"], "failed")
        rows[-1]["minute"] = 481
        with self.assertRaises(ValueError):
            summarize(self.soak)

    def test_check_requires_a_matched_set_and_field_evidence(self):
        with tempfile.TemporaryDirectory() as folder:
            def write(data):
                path = Path(folder) / (data["kind"] + ".json")
                path.write_text(json.dumps(data), encoding="utf-8")
                return path

            connection, recovery, soak = map(write, [self.connections, self.recovery, self.soak])
            result = check_reliability([recovery, soak])
            self.assertEqual(result["pending"], ["connections.missing"])
            with self.assertRaises(ValueError):
                check_reliability([connection, connection, recovery, soak])
            write(dict(self.recovery, config=dict(self.recovery["config"], version="other")))
            with self.assertRaises(ValueError):
                check_reliability([connection, recovery, soak])
            write(self.recovery)
            for change in [dict(source="synthetic"), dict(source=None), dict(evidence=" "),
                           dict(config=dict(self.connections["config"], network_scope="wan"))]:
                write(dict(self.connections, **change))
                result = check_reliability([connection, recovery, soak])
                self.assertEqual(result["status"], "incomplete")
            write(self.connections)

            def cli(*args):
                return subprocess.run([sys.executable, Path(__file__).with_name("stream_report.py"), *args],
                                      text=True, capture_output=True)

            checked = cli("--check", connection, recovery, soak)
            self.assertEqual(checked.returncode, 0, checked.stderr)
            report = json.loads(checked.stdout)
            self.assertTrue(report["manual_review_required"])
            self.assertEqual(report["records"]["recovery"]["record_sha256"],
                             hashlib.sha256(recovery.read_bytes()).hexdigest())
            self.assertEqual(cli("--check", connection).returncode, 1)
            write(dict(self.connections, reconnect_ms=[None] * 19 + [200]))
            self.assertEqual(cli(connection).returncode, 0, "single-file statistics remain usable")
            checked = cli("--check", connection, recovery, soak)
            self.assertEqual(checked.returncode, 1)
            self.assertEqual(json.loads(checked.stdout)["status"], "failed")
            self.assertEqual(cli("--check", connection, connection).returncode, 2)
            connection.write_text('{"reconnect_ms": ["failed"],' + json.dumps(self.connections)[1:],
                                  encoding="utf-8")
            self.assertEqual(cli("--check", connection, recovery, soak).returncode, 2)


if __name__ == "__main__":
    unittest.main()
