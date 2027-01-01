"""Rebuild the December 22 JetHTTP tables from the two archived runs."""
from pathlib import Path
from statistics import median
import report

ROOT = Path(__file__).resolve().parents[3]
SOURCE = ROOT / 'docs/benchmarks/jethttp-20261222'


def score(data, server, level, rounds):
    return median(len(report.METHODS) / sum(1/data[i,server,level,v]['req_s']
                  for v in report.METHODS) for i in range(rounds))


def table(title, headers, rows, opened=False):
    lines = [
        '  <details open>' if opened else '  <details>',
        f'    <summary>{title}</summary>',
        f'    <div class="network-table" tabindex="0" role="region" aria-label="{title}">',
        '      <table class="docker-grid">',
        '        <thead>',
        '          <tr>',
        *(f'            <th scope="col">{h}</th>' for h in headers),
        '          </tr>',
        '        </thead>',
        '        <tbody>',
    ]
    for label, main, *values in rows:
        assert len(values) == len(headers) - 2
        lines.extend([
            '          <tr>',
            f'            <th scope="row">{label}</th>',
            f'            <td><strong>{main}</strong></td>',
            *(f'            <td data-label="{h}">{x}</td>' for h, x in zip(headers[2:], values)),
            '          </tr>',
        ])
    lines.extend(['        </tbody>', '      </table>', '    </div>', '  </details>'])
    return '\n'.join(lines)


LABELS = {**report.CROSS, 'jet-single': 'Shan\'raq JetHTTP', 'jethttp': 'Shan\'raq JetHTTP Batch',
          'fiber': 'Fiber 3.7.0'}


LABELS.pop('net-http')


def matrices():
    memory = report.load(SOURCE/'memory.csv', cross=True, archive=True)
    postgres = report.load(SOURCE/'postgres.csv', cross=True, archive=True, postgres=True, pool_size=64)
    report.audit_sql(SOURCE/'sql.csv', postgres)
    return [('In memory', memory), ('PostgreSQL 16.14 · pool of 64', postgres)]


def ranking(data):
    for server in sorted(LABELS, key=lambda s: score(data, s, 128, 4), reverse=True):
        def cost(metric):
            return median(sum(data[i,server,128,v][metric] for v in report.METHODS) /
                          len(report.METHODS) for i in range(4))
        p99 = median(data[i,server,128,'GET']['p99_us'] for i in range(4))
        yield (LABELS[server], f'{score(data,server,128,4):,.0f} ops/s',
               f'{score(data,server,8,4):,.0f}', f'{cost("cpu_us"):.2f}',
               f'{cost("bytes_req"):,.0f}', f'{p99/1000:.3f}')


HEADERS = ['Server', '128 connections', '8 conn. ops/s', 'CPU µs/op', 'B/op', 'GET p99 ms']


def render():
    tables = [table(title, HEADERS, ranking(data), True) for title, data in matrices()]
    return '\n'.join(['{{define "jet-tables"}}', *tables, '{{end}}', ''])


def markdown():
    lines = []
    for title, data in matrices():
        lines += ['## ' + title, '', ' | '.join(HEADERS), '--- | ---: | ---: | ---: | ---: | ---:']
        lines.extend(' | '.join(row) for row in ranking(data))
        lines.append('')
    return '\n'.join(lines)


if __name__ == '__main__':
    print(render(),end='')
