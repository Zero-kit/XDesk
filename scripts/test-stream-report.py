"""Synthetic fixtures only. These values are never published as measurements."""
import copy
import unittest

from stream_report import summarize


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


if __name__ == "__main__":
    unittest.main()
