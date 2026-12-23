import unittest
from performance_compare import compare


class Comparison(unittest.TestCase):
    def test_signed_growth(self):
        for before in (-3.72, 0, 3.72):
            report = {"version": 3, "host": "test", "mode": "full", "gpu": "test", "seconds": 15,
                      "metrics": {"growthMiB": -12.38, "fps": 50, "new": 0}}
            old = dict(report, metrics={"growthMiB": before, "fps": 40, "old": 0})
            compare(report, old)
            self.assertEqual(report["changes_mib"], {"growthMiB": round(-12.38-before, 2)})
            self.assertEqual(report["changes_percent"], {"fps": 25})
            self.assertEqual(report["missing_current"], ["old"])
            self.assertEqual(report["missing_baseline"], ["new"])

    def test_incompatible(self):
        with self.assertRaises(RuntimeError):
            compare({"version": 3}, {"version": 2})
