import csv
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

import report
import snapshot


class Comparison(unittest.TestCase):
    def setUp(self):
        tmp = TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / 'rounds.csv'
        self.rows = []
        for i in range(4):
            for j in range(10):
                idx = (j + 5*(i//2)) % 10
                name = list(report.NAMES)[9-idx if i % 2 else idx]
                for level in ([128, 8] if i % 2 else [8, 128]):
                    for verb in report.METHODS:
                        rate = 200 if verb == 'GET' else 100
                        self.rows.append([i, name, level, verb, 65536, rate] + [1]*(len(report.METRICS)-1))

    def parse(self, rows, pair=False):
        with self.path.open('w') as f:
            writer = csv.writer(f)
            writer.writerow(['round','server','connections','method','requests'] + report.METRICS)
            writer.writerows(rows)
        return report.load(self.path, pair)

    def test_paired(self):
        rows = []
        for i in range(8):
            order = ['III', 'IV'] if i in (0, 2, 5, 7) else ['IV', 'III']
            for build in order:
                for level in ([128, 8] if i % 2 else [8, 128]):
                    for verb in report.METHODS:
                        rate = 120 if build == 'IV' else 100
                        latency = 4 if build == 'IV' else 5
                        rows.append([i,build,level,verb,65536,rate] + [latency]*(len(report.METRICS)-1))
        out = report.paired(self.parse(rows, True))
        self.assertIn('|Equal count|req_s|100.000|120.000|+20.00%|8/8|', out)
        self.assertIn('|GET|p999_us|5.000|4.000|+20.00%|8/8|', out)
        for bad in (rows[:-1], rows[10:20] + rows[:10] + rows[20:]):
            with self.assertRaises(ValueError):
                self.parse(bad, True)

    def test_published_snapshot(self):
        page = snapshot.ROOT/'cmd/site/templates/jet-tables.html'
        self.assertEqual(page.read_text(), snapshot.render())

    def test_equal_count(self):
        out = report.report(self.parse(self.rows))
        self.assertIn('|Gorilla Mux|100|200|100|100|100|111|111–111|', out)

    def test_partial_duplicate_or_unbalanced(self):
        for rows in (self.rows[:-1], self.rows + self.rows[:1], self.rows[::-1]):
            with self.assertRaises(ValueError):
                self.parse(rows)

    def test_invalid_sample(self):
        for column, bad in [(4, 2), (5, 'nan'), (6, 80), (7, -1)]:
            row = self.rows[0].copy()
            row[column] = bad
            with self.assertRaises(ValueError):
                self.parse([row] + self.rows[1:])


if __name__ == '__main__':
    unittest.main()
