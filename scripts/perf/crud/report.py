"""Fail closed on partial CRUD runs. Compare like phases and concurrency only."""
import csv
import itertools
import math
import sys
from pathlib import Path
from statistics import median

NAMES = {
    'jethttp': 'Shanraq JetHTTP', 'fiber': 'Fiber', 'fasthttp': 'fasthttp',
    'gin': 'Gin', 'goravel': 'Goravel (Gin)', 'laravel': 'Laravel Go',
    'echo': 'Echo', 'chi': 'Chi', 'gorilla': 'Gorilla Mux', 'net-http': 'net/http',
}
METHODS = ['POST', 'GET', 'PUT', 'PATCH', 'DELETE']
LEVELS = [8, 128]
METRICS = ['req_s', 'p50_us', 'p95_us', 'p99_us', 'p999_us', 'cpu_us',
           'bytes_req', 'allocs_req', 'gc', 'rss_mib', 'client_cpu_pct']


def load(path, pair=False):
    rounds = range(8 if pair else 4)
    expected = set(itertools.product(rounds, ['III','IV'] if pair else NAMES, LEVELS, METHODS))
    data = {}
    with path.open() as f:
        for row in csv.DictReader(f):
            key = int(row['round']), row['server'], int(row['connections']), row['method']
            if key not in expected or row['requests'] != '65536':
                raise ValueError(f'unexpected or repeated window {key}')
            expected.remove(key)
            m = {k: float(row[k]) for k in METRICS}
            if any(not math.isfinite(x) or x < 0 or x == 0 and k != 'gc' for k, x in m.items()):
                raise ValueError(f'invalid measurements {key}')
            if not m['p50_us'] <= m['p95_us'] <= m['p99_us'] <= m['p999_us']:
                raise ValueError(f'unordered percentiles {key}')
            data[key] = m
    if expected:
        raise ValueError(f'missing {len(expected)} windows')
    # A full CSV with the wrong rotation can still bias the comparison.
    order = list(NAMES)
    schedule = []
    for i in rounds:
        sequence = order if i < 2 else order[5:] + order[:5]
        if i % 2:
            sequence = sequence[::-1]
        if pair:
            sequence = ['IV', 'III'] if (i+i//4) % 2 else ['III', 'IV']
        schedule.extend(itertools.product([i], sequence, LEVELS[::-1] if i % 2 else LEVELS, METHODS))
    if list(data) != schedule:
        raise ValueError('unexpected server, concurrency or phase order')
    return data


def report(data):
    lines = ['# JetHTTP IV · local CRUD comparison', '',
             'Four closed-loop Docker rounds on one host. Each method has its own timed phase on persistent HTTP/1.1 sockets. '
             'One common in-memory application, JSON codec, ID, deadline and response checks. No database, disk, TLS or WAN. '
             'The same executable contains all ten adapters. RSS includes shared dependencies and the in-memory store. '
             'The client uses four virtual CPUs and the server uses two. No client or server shares a virtual CPU within a run.', '',
             'Each cell uses the median of four measurements of 65,536 requests. '
             'Latencies are medians of window percentiles. Individual p99.9 values have about 66 observations in the upper tail. '
             'The equal-count score is the median of the four round-wise harmonic means of the five rates. '
             'It excludes setup, warm-up and post-delete checks and does not model mixed traffic.', '',
             '[Raw measurements](rounds.csv) · [Versions](modules.txt) · [Run log](run.log)', '']
    for level in LEVELS:
        def cell(name, verb, metric):
            return median(data[i, name, level, verb][metric] for i in range(4))

        def score(name, i):
            return len(METHODS) / sum(1/data[i, name, level, v]['req_s'] for v in METHODS)

        scores = {name: [score(name, i) for i in range(4)] for name in NAMES}
        order = sorted(NAMES, key=lambda name: median(scores[name]), reverse=True)
        lines += [f'## {level} connections', '',
                  '### Requests per second', '',
                  '|Server|POST|GET|PUT|PATCH|DELETE|Equal count|Round range|',
                  '|---|---:|---:|---:|---:|---:|---:|---:|']
        for name in order:
            results = scores[name]
            rates = '|'.join(f'{cell(name,v,"req_s"):,.0f}' for v in METHODS)
            lines.append(f'|{NAMES[name]}|{rates}|{median(results):,.0f}|{min(results):,.0f}–{max(results):,.0f}|')
        for v in METHODS:
            lines += ['', f'### {v}', '',
                      '|Server|Req/s|p50 µs|p95 µs|p99 µs|p99.9 µs|CPU µs/req|B/req|Allocs/req|GC|RSS MiB|Client CPU %|p99.9 round range µs|',
                      '|---|'+'---:|'*(len(METRICS)+1)]
            for name in sorted(order, key=lambda n: cell(n,v,'req_s'), reverse=True):
                values = '|'.join(f'{cell(name,v,k):,.3f}' for k in METRICS)
                tails = [data[i, name, level, v]['p999_us'] for i in range(4)]
                lines.append(f'|{NAMES[name]}|{values}|{min(tails):,.3f}–{max(tails):,.3f}|')
        lines.append('')
    return '\n'.join(lines)


def paired(data):
    lines = ['# JetHTTP IV vs III · local Docker experiment', '',
             'Eight paired rounds. Each server runs alone with two vCPUs. The client has four separate vCPUs on the same host. '
             'Each phase has 65,536 HTTP/1.1 requests over warm sockets. The application uses memory only, polls Err and checks its deadline and ID. '
             'Blocking on Done or deriving a cancelable context triggers the timer path and has different costs.', '',
             'Each row shows the median across rounds for each build, the median paired change (positive means better), '
             'strict wins and the observed IV range. Rate is higher-is-better. Other metrics are lower-is-better. '
             'The equal-count rate uses the harmonic mean across five sequential phases in each round. '
             'Percentiles stay separate by method. No filtering or outlier removal.', '',
             '[Measurements](rounds.csv) · [Modules](modules.txt) · [Run log](run.log)', '']
    for level in LEVELS:
        lines += [f'## {level} connections', '',
                  '|Method|Metric|III|IV|Gain|Wins|IV range|',
                  '|---|---|---:|---:|---:|---:|---:|']
        for verb in ['Equal count'] + METHODS:
            for key in (['req_s'] if verb == 'Equal count' else METRICS[:9]):
                def series(build):
                    if verb == 'Equal count':
                        return [len(METHODS)/sum(1/data[i,build,level,v][key] for v in METHODS) for i in range(8)]
                    return [data[i,build,level,verb][key] for i in range(8)]
                a,b = series('III'),series('IV')
                sign = 1 if key == 'req_s' else -1
                diff = [sign*(y-x) for x,y in zip(a,b)]
                wins = sum(d>0 for d in diff)
                gain = '—' if not all(a) else f'{median(100*d/x for d,x in zip(diff,a)):+.2f}%'
                lines.append(f'|{verb}|{key}|{median(a):,.3f}|{median(b):,.3f}|{gain}|{wins}/8|{min(b):,.3f}–{max(b):,.3f}|')
        lines.append('')
    return '\n'.join(lines)


if __name__ == '__main__':
    out = Path(sys.argv[1])
    if sys.argv[2:] not in ([], ['--pair']):
        raise SystemExit('Expected an output directory and optional --pair')
    pair = sys.argv[2:] == ['--pair']
    data = load(out/'rounds.csv', pair)
    text = paired(data) if pair else report(data)
    (out/'summary.md').write_text(text, encoding='utf-8')
    print(out/'summary.md')
