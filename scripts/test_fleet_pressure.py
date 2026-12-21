import contextlib
import io
import unittest
from collections import Counter

from fleet_pressure import report_latency


class LatencyTest(unittest.TestCase):
    def report(self, *histograms):
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            report_latency("NEW TCP", histograms)
        return output.getvalue().strip()

    def test_empty(self):
        self.assertEqual(self.report(Counter()), "")

    def test_combines_samples_before_ranking(self):
        self.assertEqual(self.report(Counter({3: 19}), Counter({1200: 1})),
                         "QA NEW TCP MS 20 p95 3 max 1200")

    def test_rounds_up_rank(self):
        self.assertEqual(self.report(Counter({3: 18, 7: 1, 1200: 2})),
                         "QA NEW TCP MS 21 p95 1200 max 1200")
