"""Audit an isolated pair of Round 23-style Database Updates runs."""
import json
from pathlib import Path
import re
from statistics import median
import sys

LEVELS = (1, 5, 10, 15, 20)


def verify(body, key):
    rows = json.loads(body)
    expected = min(500, max(1, int(key))) if key.isdecimal() else 1
    if not isinstance(rows, list) or len(rows) != expected:
        raise ValueError(f'bad result count for q={key}')
    for row in rows:
        if set(row) != {'id', 'randomNumber'} or any(type(v) is not int or not 1 <= v <= 10000 for v in row.values()):
            raise ValueError(f'invalid world row for q={key}')


def parse(raw):
    if re.search('Socket errors|Non-2xx|unable to connect|error connecting', raw, re.I):
        raise ValueError('wrk reported errors')
    sections = re.split(r'Queries: (\d+) for ', raw)
    if tuple(map(int, sections[1::2])) != LEVELS:
        raise ValueError('incomplete or out-of-order query series')
    windows = re.findall(r'Running (\d+)s test @ http://tfb-server:8080/update\?q=(\d+)\s+'
                         r'(\d+) threads and (\d+) connections', raw)
    expected = [(5, 2, 8, 8), (15, 2, 4, 512)] + [(15, q, 4, 512) for q in LEVELS]
    if [tuple(map(int, w)) for w in windows] != expected:
        raise ValueError('unexpected warm-up, thread count or request URL')
    counts = [int(x) for x in re.findall(r'(\d+) requests in ', raw)]
    if len(counts) != len(expected) or min(counts) < 1:
        raise ValueError('missing primer, warm-up or measurements')
    results = []
    for q, section in zip(LEVELS, sections[2::2]):
        if f'/update?q={q}\n' not in section:
            raise ValueError('wrong route')
        matches = re.findall(r'(\d+) requests in ([\d.]+)s', section)
        if len(matches) != 1:
            raise ValueError('missing or duplicate window')
        n, elapsed = matches[0]
        if not 14.95 <= float(elapsed) <= 16:
            raise ValueError('unexpected window duration')
        results.append(int(n)//15)
    return results, sum(n*q for n,q in zip(counts, (2, 2, *LEVELS)))


def report(out):
    modules = (out/'modules.txt').read_text()
    if not re.search(r'dep\s+github.com/gofiber/fiber/v3\s+v3[.]7[.]0\s', modules):
        raise ValueError('expected Fiber v3.7.0')
    rows, tails = [], []
    for i, name in enumerate(('fiber','jet','jet','fiber')):
        stem = out/f'{i}-{name}'
        raw = stem.with_suffix('.log').read_text()
        scores, required = parse(raw)
        p99 = re.findall(r'99%\s+([\d.]+(?:us|ms|s))', raw)
        if len(p99) != 7:
            raise ValueError('missing latency percentile')
        tails.append(p99[2:])
        read, updated, count, valid = map(int, stem.with_suffix('.sql').read_text().strip().split('|'))
        # wrk can stop before the final response on each connection.
        allowance = 8*2 + 512*(2+sum(LEVELS))
        if not required <= read <= required + allowance or read != updated or count != 10000 or valid != count:
            raise ValueError(f'SQL audit failed for {stem}')
        rows.append(scores)
    lines = ['# Database Updates · Fiber 3.7.0 and JetHTTP · PostgreSQL 17 · 512 connections', '',
             'Two runs per adapter in reverse order. Each cell is a successful HTTP request count divided '
             'by the nominal 15 seconds and rounded down, as in Round 23. No cross-host ranking.', '',
             '|Rows per request|Fiber 1|JetHTTP 1|JetHTTP 2|Fiber 2|Fiber median|JetHTTP median|JetHTTP vs Fiber|',
             '|---:|---:|---:|---:|---:|---:|---:|---:|']
    for q, values in zip(LEVELS, zip(*rows)):
        f, j = median((values[0], values[3])), median(values[1:3])
        lines.append(f'|{q}|'+ '|'.join(f'{v:,}' for v in values) + f'|{f:,.1f}|{j:,.1f}|{100*(j/f-1):+.2f}%|')
    lines += ['', '## wrk p99 latency', '',
              '|Rows per request|Fiber 1|JetHTTP 1|JetHTTP 2|Fiber 2|', '|---:|---:|---:|---:|---:|']
    for q, samples in zip(LEVELS, zip(*tails)):
        lines.append(f'|{q}|'+'|'.join(samples)+'|')
    lines.extend(['', 'See [settings](settings.txt), [versions](modules.txt) and the adjacent raw wrk logs. '
                  'SQL counts include primer, warm-up and in-flight requests at window boundaries.'])
    return '\n'.join(lines)+'\n'


if __name__ == '__main__':
    if len(sys.argv) == 3 and sys.argv[1] == '--verify':
        verify(sys.stdin.read(), sys.argv[2])
    else:
        folder = Path(sys.argv[1])
        (folder/'summary.md').write_text(report(folder))
        print(folder/'summary.md')
