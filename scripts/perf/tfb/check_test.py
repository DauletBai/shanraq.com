import json
import unittest
from pathlib import Path
from tempfile import TemporaryDirectory

import check


class Updates(unittest.TestCase):
    def test_validation(self):
        row = {'id': 1, 'randomNumber': 10000}
        for q in ('', '0', 'foo', '1'):
            check.verify(json.dumps([row]), q)
        check.verify(json.dumps([row]*500), '501')
        for bad in ([], [row, row], [dict(row, id=True)], [dict(row, randomNumber=10001)]):
            with self.assertRaises(ValueError):
                check.verify(json.dumps(bad), '1')

    def sample(self):
        raw = ('Running 5s test @ http://tfb-server:8080/update?q=2\n8 threads and 8 connections\n'
               '800 requests in 5.01s\nRunning 15s test @ http://tfb-server:8080/update?q=2\n'
               '4 threads and 512 connections\n500 requests in 15.01s\n')
        for q in check.LEVELS:
            raw += f'Queries: {q} for jet\nRunning 15s test @ http://tfb-server:8080/update?q={q}\n'
            raw += '4 threads and 512 connections\n152 requests in 15.08s\n'
        return raw

    def test_load(self):
        raw = self.sample()
        self.assertEqual(check.parse(raw), ([10]*5, 2600+152*51))
        for bad in ('Socket errors: timeout 1\n'+raw, raw+'Non-2xx or 3xx responses: 1',
                    raw.replace('512', '128'), raw.replace('15.08s', '5.08s'),
                    raw.replace('Queries: 10', 'Queries: 15'), raw.split('Queries: 20')[0]):
            with self.assertRaises(ValueError):
                check.parse(bad)


    def test_report(self):
        with TemporaryDirectory() as tmp:
            out = Path(tmp)
            raw = self.sample() + ' 99%   1.10ms\n'*7
            for i, name in enumerate(('fiber', 'jet', 'jet', 'fiber')):
                (out/f'{i}-{name}.log').write_text(raw)
                (out/f'{i}-{name}.sql').write_text('10352|10352|10000|10000')
            modules = out/'modules.txt'
            modules.write_text('dep github.com/gofiber/fiber/v3 v3.6.0 test')
            with self.assertRaises(ValueError):
                check.report(out)
            modules.write_text('dep github.com/gofiber/fiber/v3 v3.7.0 test')
            self.assertIn('|20|10|10|10|10|10.0|10.0|+0.00%|', check.report(out))
            for corrupt in ('10352|10351|10000|10000', '1|1|10000|10000', '10352|10352|10000|9999'):
                (out/'2-jet.sql').write_text(corrupt)
                with self.assertRaises(ValueError):
                    check.report(out)


if __name__ == '__main__':
    unittest.main()
