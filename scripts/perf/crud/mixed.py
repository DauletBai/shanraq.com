"""Validate mixed traffic and PostgreSQL counts before reporting medians."""
import csv
import math
from pathlib import Path
from statistics import median
import sys


def report(out, smoke):
    n, rounds = (1024, 1) if smoke else (4096, 8)
    profiles = ['pgx', 'binary', 'hybrid', 'scheduled']
    order = [(r, profiles[(j+r//2+2*(r%2))%4]) for r in range(rounds) for j in (0, 1, 3, 2)]
    with (out/'sql.csv').open() as f:
        sql = list(csv.reader(f))[1:]
    cycles = 2*(n+512)+136
    w = 2*cycles
    if sql != [list(map(str, (r, name, w, 17*cycles+4*n, w, w, w, 4*w+17*cycles, 0))) for r, name in order]:
        raise ValueError('SQL audit or profile order mismatch')
    with (out/'rounds.csv').open() as f:
        rows = list(csv.DictReader(f))
    expected = [(r, name, c, k) for r, name in order for c in ((128,8) if r%2 else (8,128))
                for k in ((16,1) if r//2%2 else (1,16))]
    for row, (r, name, c, k) in zip(rows, expected, strict=True):
        if list(row.values())[:5] != list(map(str,(r,name,c,k,n*(4+k)))):
            raise ValueError('missing or reordered window')
        for key, value in list(row.items())[5:]:
            v = float(value)
            if not math.isfinite(v) or v < 0 or (v == 0 and 'wait' not in key):
                raise ValueError(key)
        if name != 'scheduled' and float(row['gate_wait_us']):
            raise ValueError('unexpected admission delay')
    if smoke:
        return 'Mixed traffic smoke check passed. No ranking.\n'
    text = ['# JetHTTP XVII · mixed PostgreSQL traffic', '',
            'Eight rounds, 64 connections to PostgreSQL. Medians per window. Each HTTP operation runs one committed statement. Wait times are totals per HTTP request. Changes are relative to pgx.', '',
            '|Clients|GET %|Profile|req/s|Change|Wins|GET p99 µs|Write p99 µs|CPU µs|B/op|Pool wait µs|Gate wait µs|', '|'+'---|'*12]
    for c in ('8','128'):
        for k in ('1','16'):
            for name in profiles:
                group = [x for x in rows if (x['connections'],x['reads'],x['server'])==(c,k,name)]
                rates = [float(x['req_s']) for x in group]
                if name=='pgx':
                    base = rates
                wins = '—' if name=='pgx' else str(sum(a>b for a,b in zip(rates,base)))+'/8'
                delta = median(rates)/median(base)-1
                costs = '|'.join(f'{median(float(x[key]) for x in group):.2f}' for key in list(group[0])[6:])
                text.append(f'|{c}|{20 if k=="1" else 80}|{name}|{median(rates):.2f}|{delta:+.2%}|{wins}|{costs}|')
    return '\n'.join(text)+'\n'


if __name__ == '__main__':
    folder = Path(sys.argv[1])
    result = report(folder, sys.argv[2]=='--check-mixed')
    (folder/'summary.md').write_text(result)
    print(result)
