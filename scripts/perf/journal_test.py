"""Offline regression checks for the private performance journal."""
import unittest
from unittest.mock import patch
from pathlib import Path
from tempfile import TemporaryDirectory

import journal as j


def phase(source='a', adapter='jet-single', **overrides):
    r = dict(time='2026-12-22T20:00:00', source=source, status='measured',
             power='Battery', suite='CRUD · RAM', profile='loopback', scenario='GET',
             adapter=adapter, clients='128', size='65536', round='0', value=100,
             unit='req/s', cpu_us=2, p99_us=10)
    r.update(overrides)
    return r


class JournalTest(unittest.TestCase):
    def test_equal_requests_use_elapsed_time(self):
        rows = [phase(scenario=k) for k in ('POST', 'GET', 'PUT', 'PATCH', 'DELETE', 'GET8')]
        rows[0].update(value=50, cpu_us=7)
        rows[-1].update(value=10000, cpu_us=1)
        score, = j.crud_scores(rows)
        self.assertAlmostEqual(score['value'], 500/6)
        self.assertEqual(score['cpu_us'], 3)
        self.assertEqual(score['size'], 327680)
        self.assertNotIn('p99_us', score)
        for invalid in (rows[1:], rows+rows[:1], [*rows[:4], phase(scenario='DELETE', size=1024)]):
            self.assertFalse(list(j.crud_scores(invalid)))

    def test_medians_and_matching_controls(self):
        rows = [phase(adapter=adapter, value=scale*v, round=i)
                for adapter,scale in [('readhttp',1),('jet-single',2)]
                for i,v in enumerate((10,25,35,900))]
        a,b = j.summary(rows)
        self.assertEqual(a['value'], 30)
        self.assertEqual(b['vs_control'], 100)
        self.assertNotIn('vs_control', j.summary(rows[:-1])[-1])

    def test_history_never_splices_profiles_or_participant_sets(self):
        rows = [phase(), phase('db', suite='CRUD · PG'), phase('network', profile='bridge'),
                phase('external', power='AC'), phase('matrix'), phase('matrix','fiber'),
                phase('larger', size='131072'), phase('repeat'), phase('repeat', round=1),
                phase('failed', status='incomplete'), phase('b', value=95)]
        out = j.summary(rows)
        self.assertFalse(any('previous' in x for x in out[:-1]))
        self.assertEqual(out[-1]['previous_source'], 'a')
        self.assertEqual(out[-1]['previous'], -5)
        self.assertTrue(all('dec20' not in x for x in out))

    def test_reject_missing_or_erroneous_windows(self):
        with self.assertRaises(ValueError):
            j.standard([])
        with TemporaryDirectory() as tmp, patch.object(j,'ROOT',Path(tmp)):
            d=Path(tmp)
            (d/'summary.md').write_text('JetHTTP · test')
            f=d/'rounds.csv'
            f.write_text('round,server,connections,method,requests,req_s,errors\n0,fiber,8,GET,65536,100,0\n')
            (d/'postgres.txt').touch()
            self.assertEqual(next(j.measurements(f))['status'], 'incomplete')
            (d/'sql.csv').write_text('round,server,remaining\n0,fiber,2\n')
            self.assertEqual(next(j.measurements(f))['status'], 'incomplete')
            f.write_text(f.read_text().replace(',100,0',',100,1'))
            self.assertEqual(next(j.measurements(f))['status'], 'errors')

    def test_host_samples_preserve_actual_time_and_server(self):
        with TemporaryDirectory() as tmp, patch.object(j,'ROOT',Path(tmp)):
            f=Path(tmp)/'host.txt'
            f.write_text('round=0 pool=readhttp phase=start time=2026-12-22T17:00:00Z\n'
                         'vm.swapusage: total = 2048.00M  used = 3.50M\nSwapouts: 40.\n')
            row, = j.host(f)
            self.assertEqual((row['adapter'],row['time'],row['value'],row['swap_outs']),
                             ('readhttp','2026-12-22T22:00:00',3.5,40))


if __name__ == '__main__':
    unittest.main()
