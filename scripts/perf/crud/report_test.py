import csv
from pathlib import Path
from tempfile import TemporaryDirectory
import unittest

import report
import pools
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

    def parse(self, rows, pair=False, builds=('III', 'IV'), **options):
        with self.path.open('w') as f:
            writer = csv.writer(f)
            extra = ['syscw'] if rows and len(rows[0]) == 6 + len(report.METRICS) else []
            writer.writerow(['round','server','connections','method','requests'] + report.METRICS + extra)
            writer.writerows(rows)
        return report.load(self.path, pair, builds, **options)

    def paired_rows(self):
        rows = []
        for i in range(8):
            order = ['III', 'IV'] if i in (0, 2, 5, 7) else ['IV', 'III']
            for build in order:
                for level in ([128, 8] if i % 2 else [8, 128]):
                    for verb in report.METHODS:
                        rate = 120 if build == 'IV' else 100
                        latency = 4 if build == 'IV' else 5
                        rows.append([i,build,level,verb,65536,rate] + [latency]*(len(report.METRICS)-1))
        return rows

    def test_focus_rotation(self):
        rows = []
        for i, order in enumerate(("0123", "3210", "2301", "1032")):
            for j in order:
                name = list(report.FOCUS)[int(j)]
                for n in ([128, 8] if i % 2 else [8, 128]):
                    for method in ("POST", "GET", "GET8", "PUT", "PATCH", "DELETE"):
                        rate = 120 if name == "after" else 100
                        rows.append([i, name, n, method, 65536, rate] + [1] * len(report.METRICS))
        data = self.parse(rows, cross=True, focus=True)
        result = report.report(data, cross=True, focus=True)
        self.assertIn("within-round change +20.00%", result)
        self.assertIn("4/4 wins", result)
        for bad in [rows[:-1], rows[12:24] + rows[:12] + rows[24:]]:
            with self.assertRaises(ValueError):
                self.parse(bad, cross=True, focus=True)

    def test_phase_costs(self):
        data = {}
        for i in range(4):
            for method in report.METHODS:
                old = dict(req_s=100, cpu_us=10, p99_us=100, p999_us=200)
                new = dict(old)
                if method == 'GET':
                    new.update(req_s=200, cpu_us=8, p99_us=110, p999_us=150)
                elif method == 'PUT':
                    new['req_s'] = 50
                data[i, 'before', 8, method] = old
                data[i, 'after', 8, method] = new
        # A single long window must count in wall time but not dominate the median.
        data[0, 'after', 8, 'GET'].update(req_s=100, cpu_us=1000)
        rows = report.phase_costs(data, 8, 100)
        self.assertIn('|GET|4.0000|2.5000|+1.5000|-20.00%|+10.00%|-25.00%|', rows)
        self.assertIn('|PUT|4.0000|8.0000|-4.0000|+0.00%|+0.00%|+0.00%|', rows)
        self.assertIn('|Total|20.0000|22.5000|-2.5000|—|—|—|', rows)

    def test_backend(self):
        builds = ('IV', 'VII')
        rows = self.paired_rows()
        with self.assertRaises(ValueError):
            self.parse(rows, True, builds)
        for row in rows:
            row[1] = 'IV' if row[1] == 'III' else 'VII'
        out = report.paired(self.parse(rows, True, builds), builds)
        self.assertIn('JetHTTP VII vs IV', out)
        self.assertIn('|Method|Metric|IV|VII|Gain|Wins|VII range|', out)
        self.assertIn('|Equal count|req_s|100.000|120.000|+20.00%|8/8|', out)
        with self.assertRaises(ValueError):
            self.parse(rows, True)

    def test_cpu(self):
        rows = self.paired_rows()
        builds = ('V', 'VII')
        for row in rows:
            row[1] = 'V' if row[1] == 'III' else 'VII'
            if row[3] == 'GET':
                row[5 + report.METRICS.index('cpu_us')] *= 6
        out = report.paired(self.parse(rows, True, builds), builds)
        self.assertIn('JetHTTP VII vs V', out)
        self.assertIn('|Equal count|cpu_us|10.000|8.000|+20.00%|8/8|', out)
        self.assertNotIn('|Equal count|p999_us|', out)
        with self.assertRaises(ValueError):
            self.parse(rows, True, ('IV', 'VII'))

    def test_current_pair(self):
        rows = []
        for row in self.paired_rows():
            row[1] = "before" if row[1] == "III" else "after"
            rows.append(row + [65536])
            if row[3] == "GET":
                rows.append(row[:3] + ["GET8", 65536, 9000] + row[6:] + [65536])
        data = self.parse(rows, True, report.CURRENT_PAIR)
        self.assertIn("|Equal count|req_s|100.000|120.000|", report.paired(data, report.CURRENT_PAIR))
        with self.assertRaises(ValueError):
            self.parse(rows[:-1], True, report.CURRENT_PAIR)
        with self.assertRaises(ValueError):
            self.parse(rows, True, report.CURRENT_PAIR, postgres=True, pool_size=64)

    def test_cross(self):
        rows = []
        for i in range(4):
            order = list(report.CROSS)
            if i >= 2:
                half = len(order) // 2
                order = order[half:] + order[:half]
            if i % 2:
                order.reverse()
            for name in order:
                for level in ([128, 8] if i % 2 else [8, 128]):
                    for verb in ['POST', 'GET', 'GET8', 'PUT', 'PATCH', 'DELETE']:
                        rate = 9999 if verb == 'GET8' else 100
                        rows.append([i, name, level, verb, 65536, rate] + [1]*(len(report.METRICS)-1))
        for row in rows:
            if row[3] == 'GET8':
                for metric in ('bytes_req', 'allocs_req', 'cpu_us', 'gc'):
                    row[5 + report.METRICS.index(metric)] = 99
        out = report.report(self.parse(rows, cross=True), cross=True)
        self.assertIn('|JetHTTP (batch off)|1.000|1.000|1.000|20|', out)
        self.assertIn('|JetHTTP (batch off)|100|100|100|100|100|100|100–100|', out)
        current = self.path.parent
        previous = current/'previous'
        previous.mkdir()
        (previous/'rounds.csv').write_bytes(self.path.read_bytes())
        for folder in (previous, current):
            (folder/'modules.txt').write_text('same modules')
        for row in rows:
            if row[1] == 'jet-single' and row[3] == 'GET':
                row[5] = 90
        self.parse(rows, cross=True)
        self.assertIn('|JetHTTP (batch off)|128|GET|req_s|100.000|90.000|-10.00%|', report.trend(previous, current))
        (previous/'modules.txt').write_text('different modules')
        with self.assertRaises(ValueError):
            report.trend(previous, current)
        self.assertNotIn('readhttp', report.CROSS)
        for missing in ('fiber', 'jet-single', 'jethttp'):
            with self.assertRaises(ValueError):
                self.parse([r for r in rows if r[1] != missing], cross=True)
        with self.assertRaises(ValueError):
            self.parse(rows, cross=True, check=True)

    def test_postgres(self):
        # Use the complete, rotated server sequence. A memory CSV, a
        # partial audit or one leftover row must invalidate the ranking.
        rows = []
        audit = ['round,server,post,get,put,patch,delete,returned,remaining']
        for i in range(4):
            order = list(report.CROSS)
            if i >= 2:
                half = len(order) // 2
                order = order[half:] + order[:half]
            if i % 2:
                order.reverse()
            for name in order:
                audit.append(f'{i},{name},36864,106496,36864,36864,36864,221184,0')
                for level in ([128, 8] if i % 2 else [8, 128]):
                    for verb in ['POST', 'GET', 'GET8', 'PUT', 'PATCH', 'DELETE']:
                        rows.append([i, name, level, verb, 16384, 100] + [1]*len(report.METRICS))
        data = self.parse(rows, cross=True, postgres=True)
        with self.assertRaises(ValueError):
            self.parse(rows, cross=True)
        sql = self.path.with_name('sql.csv')
        sql.write_text('\n'.join(audit))
        report.audit_sql(sql, data)
        text = report.report(data, cross=True, postgres=True)
        self.assertIn('327,680 requests', text)
        self.assertIn('SQL audit', text)
        self.assertNotIn('65,536', text)
        self.assertNotIn('polling', text)
        current = self.path.parent
        previous = current/'previous'
        previous.mkdir()
        (current/'modules.txt').write_text('test module')
        (current/'postgres.txt').write_text('test settings')
        for file in (self.path, sql, current/'modules.txt', current/'postgres.txt'):
            (previous/file.name).write_bytes(file.read_bytes())
        self.assertIn('|JetHTTP (batch off)|128|POST|', report.trend(previous, current))
        (previous/'postgres.txt').write_text('different settings')
        with self.assertRaises(ValueError):
            report.trend(previous, current)
        (previous/'postgres.txt').unlink()
        with self.assertRaises(ValueError):
            report.trend(previous, current)
        for invalid in [audit[:-1], audit[::-1], audit[:-1]+[audit[-1][:-1]+'1'],
                        [s.replace('106496','106495') for s in audit]]:
            sql.write_text('\n'.join(invalid))
            with self.assertRaises(ValueError):
                report.audit_sql(sql, data)

        counters = 'pool,acquires,acquire_ns,waits,wait_ns,open_before,open_after'
        settings = current/'postgres.txt'
        original = self.path.read_text().splitlines()
        settings.write_text('pool|64\n')
        with self.assertRaises(ValueError):
            report.load(self.path, cross=True, postgres=True, pool_size=64)
        self.path.write_text(original[0]+','+counters+'\n'+''.join(
            line+',64,16384,40000,1,30000,64,64\n' for line in original[1:]))
        loaded = report.load(self.path, cross=True, postgres=True, pool_size=64)
        self.assertIn('64 pgx connections', report.report(loaded, cross=True, postgres=True, pool_size=64))
        with self.assertRaises(ValueError):
            report.load(self.path, cross=True, postgres=True)
        self.path.write_text(self.path.read_text().replace(',64,64\n', ',64,63\n', 1))
        with self.assertRaises(ValueError):
            report.load(self.path, cross=True, postgres=True, pool_size=64)

    def test_postgres_pair(self):
        builds = ('XI', 'XII')
        rows = []
        for row in self.paired_rows():
            row[1] = 'XI' if row[1] == 'III' else 'XII'
            row[4] = 16384
            rows.append(row + [32769])
            if row[3] == 'GET':
                rows.append(row[:3] + ['GET8'] + row[4:] + [32769])
        with self.assertRaises(ValueError):
            self.parse(rows, True, builds)
        data = self.parse(rows, True, builds, postgres=True)
        text = report.paired(data, builds)
        self.assertIn('655,360 requests', text)
        self.assertIn('PostgreSQL', text)
        self.assertNotIn('memory only', text)

    def test_io(self):
        rows = []
        builds = ('VI', 'VII')
        for row in self.paired_rows():
            row[1] = 'VI' if row[1] == 'III' else 'VII'
            rows.append(row)
            if row[3] == 'GET':
                rows.append(row[:3] + ['GET8', 65536, 500] + row[6:])
        with self.assertRaises(ValueError):
            self.parse(rows, True, builds)
        for row in rows:
            row.append(8193 if row[3] == 'GET8' and row[1] == 'VII' else 65537)
        out = report.paired(self.parse(rows, True, builds), builds)
        self.assertIn('|GET8|syscw|65,537.000|8,193.000|', out)
        self.assertIn('|Equal count|req_s|100.000|120.000|+20.00%|8/8|', out)
        self.assertIn('|GET8|req_s|500.000|500.000|', out)
        with self.assertRaises(ValueError):
            self.parse([r for r in rows if r[3] != 'GET8'], True, builds)

    def test_single(self):
        rows = []
        builds = ('VII', 'VIII')
        for row in self.paired_rows():
            row[1] = 'VII' if row[1] == 'III' else 'VIII'
            rows.append(row + [65537])
            if row[3] == 'GET':
                rows.append(row[:3] + ['GET8'] + row[4:] + [65537])
        out = report.paired(self.parse(rows, True, builds), builds)
        self.assertIn('BatchReads is off in both builds.', out)
        self.assertIn('|GET8|syscw|65,537.000|65,537.000|', out)
        with self.assertRaises(ValueError):
            self.parse(rows, True, ('VI', 'VIII'))

    def test_memory_and_json_controls(self):
        for builds in [('VIII', 'IX'), ('IX-value', 'IX-pointer'),
                       ('VIII', 'X'), ('IX', 'X'), ('X-value', 'X-pointer'), ('X-pointer', 'X-scratch'),
                       ('X', 'XI'), ('XI-value', 'XI-pointer'), ('XI-pointer', 'XI-scratch')]:
            with self.subTest(builds=builds):
                rows = []
                for row in self.paired_rows():
                    row[1] = builds[0] if row[1] == 'III' else builds[1]
                    row[5 + report.METRICS.index('gc')] = int(row[1] == builds[0])
                    rows.append(row + [65537])
                    if row[3] == 'GET':
                        pipeline = row[:3] + ['GET8'] + row[4:] + [65537]
                        pipeline[5 + report.METRICS.index('gc')] = 99
                        rows.append(pipeline)
                out = report.paired(self.parse(rows, True, builds), builds)
                self.assertIn('BatchReads is off in both builds.', out)
                self.assertIn(f'were 40 for {builds[0]} and 0 for {builds[1]}', out)
                self.assertEqual('Application experiment only' in out, builds[0].endswith('-value') or builds[1].endswith('-scratch'))
                rows[0][5 + report.METRICS.index('gc')] = 0.5
                with self.assertRaises(ValueError):
                    self.parse(rows, True, builds)

    def test_paired(self):
        rows = self.paired_rows()
        out = report.paired(self.parse(rows, True))
        self.assertIn('|Equal count|req_s|100.000|120.000|+20.00%|8/8|', out)
        self.assertIn('|GET|p999_us|5.000|4.000|+20.00%|8/8|', out)
        for bad in (rows[:-1], rows[10:20] + rows[:10] + rows[20:]):
            with self.assertRaises(ValueError):
                self.parse(bad, True)

    def test_published_snapshot(self):
        page = snapshot.ROOT/'cmd/site/templates/jet-tables.html'
        self.assertEqual(page.read_text(), snapshot.render())
        self.assertEqual(len(snapshot.LABELS), 10)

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


class PoolSweep(unittest.TestCase):
    def setUp(self):
        temp = TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.folder = Path(temp.name)
        self.fixture(pools.ORDER)

    def fixture(self, orders):
        self.files = {
            'rounds.csv': [['round','server','connections','method','requests', *report.METRICS,
                            'syscw','pool','acquires','acquire_ns','waits','wait_ns','open_before','open_after']],
            'sql.csv': [['round','server','post','get','put','patch','delete','returned','remaining']],
            'commits.csv': [['round','pool','workers','requests','acquire_us','begin_us','insert_us',
                             'commit_us','commit_p50_us','commit_p99_us','commit_p999_us','rows']],
            'commit-audit.csv': [['round','pool','calls','returned','remaining']],
        }
        n = 16384
        for i, order in enumerate(orders):
            for size in order:
                self.files['sql.csv'].append([i,size,36864,106496,36864,36864,36864,221184,0])
                self.files['commit-audit.csv'].append([i,size,34816,34816,34816])
                for pos, level in enumerate(([128,8] if i%2 else [8,128]), 1):
                    self.files['commits.csv'].append([i,size,level,n,1,2,3,4,5,6,7,17408*pos])
                    for verb in pools.PHASES:
                        ceiling = pools.READ_POOLS.get(size, 64 if size in ('auto', *pools.QUERIES) else size)
                        rate = 99999 if verb == 'GET8' else 100*ceiling
                        self.files['rounds.csv'].append([i,size,level,verb,n,rate] +
                            [1]*(len(report.METRICS)-1) + [2,ceiling,n,n*3000,n//2,n*2000,16 if size == "auto" else ceiling,ceiling])
        for key in self.files:
            self.write(key)

    def write(self, key):
        with (self.folder/key).open('w') as f:
            csv.writer(f).writerows(self.files[key])

    def query_fixture(self, schedule):
        self.fixture(schedule)
        (self.folder/'postgres.txt').write_text('fsync|on\nfull_page_writes|on\nsynchronous_commit|on\n')
        for i, row in enumerate(self.files['commits.csv']):
            row.insert(-1, 'transaction_p99_us' if not i else 10)
        self.write('commits.csv')

    def test_read_grid(self):
        profiles = pools.GRID_PROFILES
        self.query_fixture(pools.schedule_for(False, False, profiles))
        data, commits = pools.load(self.folder, read=profiles)
        summary = pools.report(data, commits, read=profiles)
        for api in ('pgx', 'binary'):
            self.assertIn(f'|{api}64 → {api}80|+25.00%|8/8|', summary)
        for size in (64, 80):
            self.assertIn(f'|pgx{size} → binary{size}|+0.00%|0/8|', summary)
        with self.assertRaisesRegex(ValueError, 'unexpected read profile'):
            pools.load(self.folder, read=pools.READ_PROFILES)

    def test_read_path(self):
        from itertools import permutations
        schedule = pools.schedule_for(False, False, pools.READ_PROFILES)
        for orders in (schedule[::2], schedule[1::2]):
            for column in zip(*orders):
                self.assertCountEqual(column, pools.READ_PROFILES)
            self.assertCountEqual([pair for order in orders for pair in zip(order, order[1:])],
                                  permutations(pools.READ_PROFILES, 2))
        self.query_fixture(schedule)
        data, commits = pools.load(self.folder, read=pools.READ_PROFILES)
        summary = pools.report(data, commits, read=pools.READ_PROFILES)
        self.assertIn('|read80|8,000.0|8,000–8,000|+25.00%|8/8|', summary)
        self.assertIn('|read64|6,400.0|', summary)
        self.assertIn('Transaction p99 µs', summary)
        for i in range(0, 8, 2):
            data[i, 'read80', 128, 'GET']['req_s'] = 3200
        paired = pools.read_comparison(data, 128, pools.READ_PROFILES, range(8))
        self.assertIn('|read64 → read80|-12.50%|4/8|-50.00%|+25.00%|', paired[-1])
        next(row for row in self.files['rounds.csv'] if row[1] == 'read80')[-1] = 64
        self.write('rounds.csv')
        with self.assertRaisesRegex(ValueError, 'open connections'):
            pools.load(self.folder, read=pools.READ_PROFILES)

    def test_query_pair(self):
        for order in (pools.QUERY_ORDER[::2], pools.QUERY_ORDER[1::2]):
            self.assertEqual([first for first, _ in order].count('binary'), 2)
        self.query_fixture(pools.QUERY_ORDER)
        settings = self.folder/'postgres.txt'
        data, commits = pools.load(self.folder, query=True)
        summary = pools.report(data, commits, query=True)
        self.assertIn('|binary|6,400.0|6,400–6,400|+0.00%|0/8|', summary)
        self.assertIn('Transaction p99 µs', summary)
        self.files['commits.csv'][1][-2] = 3
        self.write('commits.csv')
        with self.assertRaisesRegex(ValueError, 'shorter'):
            pools.load(self.folder, query=True)
        settings.write_text('fsync|on\nfull_page_writes|on\nsynchronous_commit|off\n')
        with self.assertRaisesRegex(ValueError, 'synchronous'):
            pools.load(self.folder, query=True)

    def test_scaling(self):
        from itertools import permutations
        for column in zip(*pools.SCALING):
            self.assertEqual(set(column), set(pools.PROFILES))
        self.assertCountEqual([pair for order in pools.SCALING for pair in zip(order, order[1:])],
                              permutations(pools.PROFILES, 2))
        self.fixture(pools.SCALING)
        data, commits = pools.load(self.folder, scaling=True)
        self.assertIn('ranged from 16 to 64', pools.report(data, commits, scaling=True))
        row = next(r for r in self.files['rounds.csv'] if r[1] == 'auto')
        for invalid in (15, 65):
            row[-1] = invalid
            self.write('rounds.csv')
            with self.assertRaises(ValueError):
                pools.load(self.folder, scaling=True)

    def test_host_deltas(self):
        path = self.folder/'host.txt'
        self.assertEqual(pools.host_summary(path), '')
        samples = []
        for i, order in enumerate(pools.ORDER):
            for size in order:
                for phase in ('start','http','commit'):
                    samples.append(f'round={i} pool={size} phase={phase} time=example\n'
                                   f'(page size of 16384 bytes)\nSwapins: {100+len(samples)}.\nSwapouts: 42.\n')
        path.write_text(''.join(samples))
        self.assertIn('53 pages and Swapouts by 0 pages', pools.host_summary(path))
        path.write_text(''.join(samples[:-1]))
        self.assertIn('unavailable', pools.host_summary(path))

    def test_balanced_rate_and_wait(self):
        from itertools import permutations
        self.assertEqual(set(pools.ORDER), set(permutations(pools.SIZES)))
        data, commits = pools.load(self.folder)
        self.assertEqual((len(data),len(commits)), (216,36))
        self.assertIn('|32|0.32|1.00|1.000|', pools.report(data,commits))
        self.assertIn('|32|3,200.0|3,200–3,200|+100.00%|6/6|50.00|2.00|', pools.report(data,commits))

    def test_bad_counters_and_missing_windows(self):
        for name, field, value in [('rounds.csv','pool',32), ('rounds.csv','acquires',123),
                                   ('rounds.csv','wait_ns',10**9), ('rounds.csv','waits',0),
                                   ('commits.csv','commit_us','nan'), ('commits.csv','rows',0),
                                   ('commits.csv','commit_p99_us',10), ('sql.csv','remaining',1),
                                   ('commit-audit.csv','calls',2)]:
            rows = self.files[name]
            col = rows[0].index(field)
            old = rows[1][col]
            rows[1][col] = value
            self.write(name)
            with self.subTest(field=field), self.assertRaises(ValueError):
                pools.load(self.folder)
            rows[1][col] = old
            self.write(name)
        for name, rows in self.files.items():
            last = rows.pop()
            self.write(name)
            with self.subTest(file=name), self.assertRaises(ValueError):
                pools.load(self.folder)
            rows.append(last)
            self.write(name)


if __name__ == '__main__':
    unittest.main()
