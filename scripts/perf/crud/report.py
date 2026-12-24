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
# Insertion order determines the order of the measured windows.
ARCHIVE_20261222 = {
    'jethttp': 'JetHTTP (batch on)', 'fiber': 'Fiber', 'fasthttp': 'fasthttp',
    'gin': 'Gin', 'goravel': 'Goravel (Gin)', 'laravel': 'Laravel Go',
    'jet-single': 'JetHTTP (batch off)', 'readhttp': 'Archived adapter',
    'echo': 'Echo', 'chi': 'Chi', 'gorilla': 'Gorilla Mux', 'net-http': 'net/http',
}
CROSS = {k: v for k, v in ARCHIVE_20261222.items() if k != "readhttp"}
FOCUS = {'before': 'JetHTTP baseline', 'after': 'JetHTTP working tree',
         'fiber': 'Fiber', 'fasthttp': 'fasthttp'}
METHODS = ['POST', 'GET', 'PUT', 'PATCH', 'DELETE']
LEVELS = [8, 128]
CURRENT_PAIR = ('before', 'after')
PIPELINE_PAIRS = {CURRENT_PAIR, ('VI', 'VII'), ('VI', 'VIII'), ('VII', 'VIII'),
                  ('VI', 'IX'), ('VII', 'IX'), ('VIII', 'IX'), ('IX-value', 'IX-pointer'),
                  ('VI', 'X'), ('VII', 'X'), ('VIII', 'X'), ('IX', 'X'), ('X-value', 'X-pointer'),
                  ('X-pointer', 'X-scratch'),
                  ('VI', 'XI'), ('VII', 'XI'), ('VIII', 'XI'), ('IX', 'XI'), ('X', 'XI'),
                  ('XI-value', 'XI-pointer'), ('XI-pointer', 'XI-scratch'),
                  ('VI', 'XII'), ('VII', 'XII'), ('VIII', 'XII'), ('IX', 'XII'), ('X', 'XII'),
                  ('XI', 'XII'), ('XII-value', 'XII-pointer'), ('XII-pointer', 'XII-scratch')}
METRICS = ['req_s', 'p50_us', 'p95_us', 'p99_us', 'p999_us', 'cpu_us',
           'bytes_req', 'allocs_req', 'gc', 'rss_mib', 'client_cpu_pct']


def metrics(row, key):
    m = {k: float(row[k]) for k in METRICS}
    if 'syscw' in row:
        m['syscw'] = int(row['syscw'])
    if any(not math.isfinite(x) or x < 0 or x == 0 and k != 'gc' for k, x in m.items()):
        raise ValueError(f'invalid measurements {key}')
    if not m['gc'].is_integer():
        raise ValueError(f'non-integer GC count {key}')
    if not m['p50_us'] <= m['p95_us'] <= m['p99_us'] <= m['p999_us']:
        raise ValueError(f'unordered percentiles {key}')
    return m


def pool_metrics(row, key, low, ceiling):
    fields = ('pool', 'acquires', 'acquire_ns', 'waits', 'wait_ns', 'open_before', 'open_after')
    if not all(row.get(k) for k in fields):
        raise ValueError(f'incomplete pool counters {key}')
    size, count, elapsed, waits, wait, before, after = (int(row[k]) for k in fields)
    if size != ceiling or not (low <= before <= ceiling and low <= after <= ceiling):
        raise ValueError(f'unexpected open connections {key}')
    if (count != int(row['requests']) or count <= 0 or elapsed <= 0 or
            not 0 <= waits <= count or not 0 <= wait <= elapsed or (not waits and wait)):
        raise ValueError(f'invalid pool counters {key}')
    return dict(acquire=elapsed/count/1000, wait=wait/count/1000, blocked=100*waits/count,
                opened=[before, after])


def load(path, pair=False, builds=('III', 'IV'), *, cross=False, check=False, postgres=False, pool_size=None, archive=False, focus=False):
    if focus and (not cross or archive or check):
        raise ValueError("focus requires a complete live comparison")
    if (check and not cross) or (cross and pair) or (postgres and not (cross or pair)):
        raise ValueError("unsupported comparison")
    if pair and builds != CURRENT_PAIR and postgres != (builds == ('XI', 'XII')):
        raise ValueError("unsupported comparison")
    if postgres and (cross or (pair and builds == CURRENT_PAIR)):
        settings = path.with_name('postgres.txt')
        markers = [line for line in settings.read_text().splitlines() if line.startswith('pool|')] if settings.exists() else []
        if markers != ([f'pool|{pool_size}'] if pool_size else []):
            raise ValueError('unexpected pool settings')
    names = ARCHIVE_20261222 if archive else FOCUS if focus else CROSS if cross else NAMES
    phases = ['POST', 'GET', 'GET8', 'PUT', 'PATCH', 'DELETE'] if cross or (pair and builds in PIPELINE_PAIRS) else METHODS
    rounds = range(1 if check else 8 if pair else 4)
    expected = set(itertools.product(rounds, builds if pair else names, LEVELS, phases))
    data = {}
    with path.open() as f:
        for row in csv.DictReader(f):
            key = int(row['round']), row['server'], int(row['connections']), row['method']
            if key not in expected or row['requests'] != ('1024' if check else '16384' if postgres else '65536'):
                raise ValueError(f'unexpected or repeated window {key}')
            expected.remove(key)
            m = metrics(row, key)
            if postgres and (cross or (pair and builds == CURRENT_PAIR)):
                if pool_size:
                    m.update(pool_metrics(row, key, pool_size, pool_size))
                elif 'pool' in row:
                    raise ValueError('unexpected pool measurements')
            data[key] = m
    if expected:
        raise ValueError(f'missing {len(expected)} windows')
    # A full CSV with the wrong rotation can still bias the comparison.
    order = list(names)
    half = len(order)//2
    schedule = []
    for i in rounds:
        sequence = order if i < 2 else order[half:] + order[:half]
        if i % 2:
            sequence = sequence[::-1]
        if pair:
            sequence = builds[::-1] if (i+i//4) % 2 else builds
        schedule.extend(itertools.product([i], sequence, LEVELS[::-1] if i % 2 else LEVELS, phases))
    if list(data) != schedule:
        raise ValueError('unexpected server, concurrency or phase order')
    if pair and builds in PIPELINE_PAIRS and not all('syscw' in m for m in data.values()):
        raise ValueError('missing syscall measurements')
    return data


def audit_sql(path, data, check=False):
    n = 1024 if check else 16384
    warm = min(n, 2048)
    writes = 2*(n+warm)
    reads = 2*(3*n+2*warm)
    expected = [[str(i), str(name), *map(str, (writes, reads, writes, writes, writes, 6*writes, 0))]
                for i, name in dict.fromkeys((i, name) for i, name, _, _ in data)]
    with path.open() as f:
        rows = list(csv.reader(f))
    if rows != [['round','server','post','get','put','patch','delete','returned','remaining'], *expected]:
        raise ValueError('missing or mismatched PostgreSQL counters')


def phase_costs(data, level, count):
    """Attribute the change in total elapsed time across equal-count CRUD windows."""
    lines = ['', '### Where the time went', '',
             'Timed seconds summed over four rounds, reconstructed from rounded rates. '
             'Positive savings mean less wall time for the same work. '
             'These totals explain the workload cost, not individual latency or the median ranking. '
             'Changes in CPU, p99 and p99.9 are median paired changes by method. Negative means lower. '
             'GET8 is excluded.', '',
             '|Method|Baseline s|Candidate s|Saved s|CPU/req|p99|p99.9|',
             '|---|---:|---:|---:|---:|---:|---:|']
    baseline = candidate = 0.0
    for method in METHODS:
        pairs = [(data[i, 'before', level, method], data[i, 'after', level, method])
                 for i in range(4)]
        old = sum(count / a['req_s'] for a, _ in pairs)
        new = sum(count / b['req_s'] for _, b in pairs)
        baseline += old
        candidate += new
        changes = [median(100 * (b[k] / a[k] - 1) for a, b in pairs)
                   for k in ('cpu_us', 'p99_us', 'p999_us')]
        lines.append(f'|{method}|{old:.4f}|{new:.4f}|{old-new:+.4f}|'
                     + '|'.join(f'{v:+.2f}%' for v in changes) + '|')
    lines.append(f'|Total|{baseline:.4f}|{candidate:.4f}|{baseline-candidate:+.4f}|—|—|—|')
    return lines


def report(data, cross=False, postgres=False, pool_size=16, focus=False):
    names = FOCUS if focus else CROSS if cross else NAMES
    title = 'JetHTTP IV · local CRUD comparison'
    setup = ('Four closed-loop Docker rounds on one host. Each method has its own timed phase on persistent HTTP/1.1 sockets. '
             'One common in-memory application, JSON codec, ID, deadline and response checks. No database, disk, TLS or WAN. '
             'The same executable contains all ten adapters. RSS includes shared dependencies and the in-memory store. '
             'The client uses four virtual CPUs and the server uses two. No client or server shares a virtual CPU within a run.')
    if postgres:
        title = 'JetHTTP ' + ('XIV' if pool_size == 64 else 'XII') + ' · PostgreSQL 16 · Docker'
        setup = ('Four rounds on one Docker host. Linux loopback connects the client (4 vCPUs) and server (2). '
                 'PostgreSQL has two separate vCPUs on the internal bridge. One adapter runs at a time. '
                 f'Each uses the same handler, four-second timeout, request IDs, strict JSON, {pool_size} pgx connections '
                 'and one autocommitted SQL statement per request. No TLS, proxy or external network. '
                 'CPU, memory and write counts refer to the HTTP process and include its database driver.')
    elif cross:
        title = 'JetHTTP · local comparison'
        setup = ('One Docker host. Separate CPU sets (server 2, client 4) on shared Linux loopback. '
                 'All adapters run the same application with a four-second polling deadline, IDs, strict JSON and response validation. '
                 'No application monitor, TLS, database or proxy. Production middleware and default framework configurations differ.')
    if focus:
        title = 'JetHTTP · release and competitor comparison'
    lines = [f'# {title}', '', setup, '']
    if cross:
        lines += ['Each client has two warm socket pools of the indicated size, only one active at a time. '
                  'GET8 sends eight GETs per write. Each latency starts before the group write and ends at that individual response. '
                  'GET8 is excluded from the five-phase CRUD rate. ' +
                  ('Both JetHTTP builds run with BatchReads off. Only the framework checkout differs.'
                   if focus else 'The two JetHTTP entries use the same executable. Only BatchReads differs.'), '']
    storage = f'PostgreSQL 16 · pool {pool_size} · synchronous commit' if postgres else 'in-memory'
    count = 16384 if postgres else 65536
    lines += [f'Each cell uses the median of four measurements of {count:,} requests. '
              f'Latencies are medians of window percentiles. Individual p99.9 values have about {round(count/1000)} observations in the upper tail. '
              'The equal-count score is the median of the four round-wise harmonic means of the five rates. '
              'It excludes setup, warm-up and post-delete checks and does not model mixed traffic.', '',
              '[Raw measurements](rounds.csv) · [Versions](modules.txt) · [Run log](run.log)', '']
    if postgres:
        lines += ['[Database settings](postgres.txt) · [SQL audit including warmup and deletion checks](sql.csv)', '']
    for level in LEVELS:
        def cell(name, verb, metric):
            return median(data[i, name, level, verb][metric] for i in range(4))

        def score(name, i):
            return len(METHODS) / sum(1/data[i, name, level, v]['req_s'] for v in METHODS)

        scores = {name: [score(name, i) for i in range(4)] for name in names}
        order = sorted(names, key=lambda name: median(scores[name]), reverse=True)
        lines += [f'## {level} connections · {storage}', '',
                  '### CRUD requests per second', '',
                  '|Server|POST|GET|PUT|PATCH|DELETE|Equal count|Round range|',
                  '|---|---:|---:|---:|---:|---:|---:|---:|']
        for name in order:
            results = scores[name]
            rates = '|'.join(f'{cell(name,v,"req_s"):,.0f}' for v in METHODS)
            lines.append(f'|{names[name]}|{rates}|{median(results):,.0f}|{min(results):,.0f}–{max(results):,.0f}|')
        if focus:
            delta = [100 * (b/a - 1) for a, b in zip(scores['before'], scores['after'])]
            lines += ['', f'JetHTTP vs baseline, median within-round change {median(delta):+.2f}%, '
                      f'range {min(delta):+.2f}% to {max(delta):+.2f}%, '
                      f'{sum(d > 0 for d in delta)}/4 wins. This is separate from the competitor ranking.']
            lines += phase_costs(data, level, count)
        if postgres or focus:
            lines += ['', '### Equal-count CRUD requests per second by round', '',
                      'The highest rate in each round is bold. Read the spread before interpreting small gaps.', '',
                      '|Server|Round 1|Round 2|Round 3|Round 4|', '|---|---:|---:|---:|---:|']
            best = [max(window) for window in zip(*scores.values())]
            for name in order:
                values = '|'.join(f'**{v:,.1f}**' if v == top else f'{v:,.1f}' for v, top in zip(scores[name], best))
                lines.append(f'|{names[name]}|{values}|')
        if cross:
            lines += ['', '### Allocation and CPU cost per CRUD request', '',
                      'Each cost is the median of four round averages over five equally sized phases. '
                      'GC is the total number of completed cycles in the 20 timed CRUD windows '
                      f'({count*20:,} requests per adapter). GET8 is excluded. Cycles can cross window boundaries. '
                      'Allocated bytes measure allocation traffic, not live heap size or RSS.', '',
                      '|Server|B/req|Allocs/req|CPU µs/req|GC cycles|', '|---|---:|---:|---:|---:|']
            for name in order:
                def cost(metric):
                    return median(sum(data[i, name, level, v][metric] for v in METHODS)/len(METHODS)
                                  for i in range(4))

                cycles = sum(int(data[i, name, level, v]['gc']) for i in range(4) for v in METHODS)
                lines.append(f'|{names[name]}|{cost("bytes_req"):,.3f}|{cost("allocs_req"):,.3f}|'
                             f'{cost("cpu_us"):,.3f}|{cycles}|')
        if cross and postgres and pool_size == 64:
            lines += ['', '### Pool access', '',
                      'Median of four round averages over the five CRUD phases. Wait divides time spent '
                      'waiting for an empty pool by all requests. Acquire includes that wait.', '',
                      '|Server|Blocked %|Wait µs/req|Acquire µs/req|', '|---|---:|---:|---:|']
            for name in order:
                values = [median(sum(data[i,name,level,v][k] for v in METHODS)/len(METHODS)
                                 for i in range(4)) for k in ('blocked','wait','acquire')]
                lines.append(f'|{names[name]}|'+'|'.join(f'{x:,.2f}' for x in values)+'|')
        if cross and 'syscw' in next(iter(data.values())):
            lines += ['', '### Process write calls per window', '',
                      'Linux syscw includes the previous stats reply and any other process writes.', '',
                      '|Server|POST|GET|GET8|PUT|PATCH|DELETE|', '|---|'+'---:|'*6]
            for name in order:
                values = '|'.join(f'{cell(name,v,"syscw"):,.1f}' for v in ['POST','GET','GET8','PUT','PATCH','DELETE'])
                lines.append(f'|{names[name]}|{values}|')
        for v in METHODS + (['GET8'] if cross else []):
            lines += ['', f'### {v}', '',
                      '|Server|Req/s|p50 µs|p95 µs|p99 µs|p99.9 µs|CPU µs/req|B/req|Allocs/req|GC|RSS MiB|Client CPU %|p99.9 round range µs|',
                      '|---|'+'---:|'*(len(METRICS)+1)]
            for name in sorted(order, key=lambda n: cell(n,v,'req_s'), reverse=True):
                values = '|'.join(f'{cell(name,v,k):,.3f}' for k in METRICS)
                tails = [data[i, name, level, v]['p999_us'] for i in range(4)]
                lines.append(f'|{names[name]}|{values}|{min(tails):,.3f}–{max(tails):,.3f}|')
        lines.append('')
    return '\n'.join(lines)


def paired(data, builds=("III", "IV"), *, postgres=False):
    old, new = builds
    io = builds in PIPELINE_PAIRS
    lines = [f'# JetHTTP {new} vs {old} · local Docker experiment', '',
             'Eight paired rounds. Each server runs alone with two vCPUs. The client has four separate vCPUs on the same host. '
             'Each phase has 65,536 HTTP/1.1 requests over warm sockets. The application uses memory only, polls Err and checks its deadline and ID. '
             'Blocking on Done or deriving a cancelable context triggers the timer path and has different costs.', '',
             'Each row shows the median across rounds for each build, the median paired change (positive means better), '
             f'strict wins and the observed {new} range. Rate is higher-is-better. Other metrics are lower-is-better. '
             'The equal-count rate uses the harmonic mean across five sequential phases in each round. '
             'Equal-count CPU and allocation costs are arithmetic means of the five equally sized phases per round. Percentiles stay separate by method. No filtering or outlier removal.', '',
             '[Measurements](rounds.csv) · [Modules](modules.txt) · [Run log](run.log)', '']
    postgres = postgres or builds == ('XI', 'XII')
    if postgres:
        lines[2] = ('Eight alternating pairs. Each server runs on two vCPUs, the client on four and PostgreSQL 16 '
                    'on two other vCPUs on the same Docker host. Each phase sends 16,384 HTTP/1.1 requests on warm sockets. '
                    'Both use default request timers and the same pgx store. [SQL audit](sql.csv) · [Settings](postgres.txt)')
    if old.endswith('-value'):
        lines += [f'Application experiment only. Both binaries use JetHTTP {old.split("-")[0]}. '
                  'The handler passes either the item value or its address to JSON. '
                  'The decoder, store, status codes and wire checks stay identical.', '']
    if new.endswith('-scratch'):
        lines += [f'Application experiment only. Both binaries use JetHTTP {old.split("-")[0]} and pass a pointer to JSON. '
                  'The candidate pools and clears the two input records after encoding. '
                  'Both use the same validation, store and response checks.', '']
    if io:
        batching = 'BatchReads is off in both builds.' if old != 'VI' else f'{new} enables BatchReads.'
        lines += ['Both builds use Docker loopback with separate warm read and write pools. '
                  f'{batching} GET8 measures eight pipelined reads per write, '
                  'timed from group start to each response and excluded from equal count. '
                  'syscw counts all Linux process writes per window, including the previous stats reply. '
                  'The last column is the raw percentage change between medians. Negative values there mean a decrease.', '']
    for level in LEVELS:
        size = 64 if builds == CURRENT_PAIR else 16
        storage = f'PostgreSQL 16 · pool {size} · synchronous commit' if postgres else 'in-memory'
        lines += [f'## {level} connections · {storage}', '']
        if io:
            totals = [sum(int(data[i, b, level, v]['gc']) for i in range(8) for v in METHODS)
                      for b in builds]
            lines += [f'Completed GC cycles across 40 timed CRUD windows ({655360 if postgres else 2621440:,} requests per build, GET8 excluded) '
                      f'were {totals[0]} for {old} and {totals[1]} for {new}. '
                      'Cycles may span windows. These counts do not measure pause duration.', '']
        lines += [f'|Method|Metric|{old}|{new}|Gain|Wins|{new} range|' + ('Median change|' if io else ''),
                  '|---|---|---:|---:|---:|---:|---:|' + ('---:|' if io else '')]
        metrics = METRICS[:10] + (['syscw'] if io else [])
        for verb in ['Equal count'] + METHODS + (['GET8'] if io else []):
            for key in (['req_s', 'cpu_us', 'bytes_req', 'allocs_req'] if verb == 'Equal count' else metrics):
                def series(build):
                    if verb == 'Equal count':
                        if key == 'req_s':
                            return [len(METHODS)/sum(1/data[i,build,level,v][key] for v in METHODS) for i in range(8)]
                        return [sum(data[i,build,level,v][key] for v in METHODS)/len(METHODS) for i in range(8)]
                    return [data[i,build,level,verb][key] for i in range(8)]
                a,b = series(old),series(new)
                sign = 1 if key == 'req_s' else -1
                diff = [sign*(y-x) for x,y in zip(a,b)]
                wins = sum(d>0 for d in diff)
                gain = '—' if not all(a) else f'{median(100*d/x for d,x in zip(diff,a)):+.2f}%'
                lines.append(f'|{verb}|{key}|{median(a):,.3f}|{median(b):,.3f}|{gain}|{wins}/8|{min(b):,.3f}–{max(b):,.3f}|')
                if io:
                    lines[-1] += f'{100*(median(b)/median(a)-1):+.2f}%|' if median(a) else '—|'
        lines.append('')
    return '\n'.join(lines)


def trend(previous, current):
    """Compare full runs only. Never substitute the published IV dataset."""
    if (previous/'modules.txt').read_bytes() != (current/'modules.txt').read_bytes():
        raise ValueError('different compiler, build settings or module graph')
    folders = previous, current
    postgres = any((folder/'postgres.txt').exists() or (folder/'sql.csv').exists() for folder in folders)
    if postgres:
        if not all((folder/'postgres.txt').is_file() and (folder/'sql.csv').is_file() for folder in folders):
            raise ValueError('incomplete or mixed database profiles')
        if (previous/'postgres.txt').read_bytes() != (current/'postgres.txt').read_bytes():
            raise ValueError('different PostgreSQL configurations')
    pool_size = 64 if postgres and 'pool|64' in (current/'postgres.txt').read_text().splitlines() else None
    runs = [load(folder/'rounds.csv', cross=True, postgres=postgres, pool_size=pool_size) for folder in folders]
    if postgres:
        for folder, data in zip(folders, runs):
            audit_sql(folder/'sql.csv', data)
    lines = ['# Local comparison over time', '',
             f'From {previous.name} to {current.name}. Changes are relative to the previous median. '
             'Higher rates and lower CPU and latency are better. Verify matching hardware, power, '
             'network and workload before interpreting these independent runs.', '',
             '|Server|Active|Method|Metric|Previous|Current|Change|',
             '|---|---:|---|---|---:|---:|---:|']
    for name, level, verb in itertools.product(('jet-single', 'jethttp'), LEVELS, METHODS + ['GET8']):
        for metric in ('req_s', 'cpu_us', 'p99_us', 'p999_us', 'bytes_req', 'allocs_req'):
            a, b = [median(data[i, name, level, verb][metric] for i in range(4)) for data in runs]
            lines.append(f'|{CROSS[name]}|{level}|{verb}|{metric}|{a:,.3f}|{b:,.3f}|{100*(b/a-1):+.2f}%|')
    return '\n'.join(lines)


if __name__ == '__main__':
    out = Path(sys.argv[1])
    if sys.argv[2:] in (['--cross-focus'], ['--postgres64-focus']):
        postgres = sys.argv[2] == '--postgres64-focus'
        data = load(out/'rounds.csv', cross=True, focus=True, postgres=postgres, pool_size=64 if postgres else None)
        if postgres:
            audit_sql(out/'sql.csv', data)
        (out/'summary.md').write_text(report(data, cross=True, postgres=postgres, pool_size=64, focus=True), encoding='utf-8')
        print(out/'summary.md')
        sys.exit(0)
    if sys.argv[2:] in (['--cross-paired'], ['--postgres64-paired']):
        postgres = sys.argv[2] == '--postgres64-paired'
        data = load(out/'rounds.csv', True, CURRENT_PAIR, postgres=postgres, pool_size=64 if postgres else None)
        if postgres:
            audit_sql(out/'sql.csv', data)
        (out/'summary.md').write_text(paired(data, CURRENT_PAIR, postgres=postgres), encoding='utf-8')
        print(out/'summary.md')
        sys.exit(0)
    if len(sys.argv) == 4 and sys.argv[2] == '--previous':
        print(trend(Path(sys.argv[3]), out))
        sys.exit(0)
    build_pairs = {'--postgres-pair': ('XI', 'XII'),
                   '--pair': ('XII-eager', 'XII-polling'), '--backend': ('IV', 'XII'), '--cpu': ('V', 'XII'),
                   '--io': ('VI', 'XII'), '--single': ('VII', 'XII'),
                   '--memory': ('VIII', 'XII'), '--scope': ('IX', 'XII'),
                   '--adaptive': ('X', 'XII'),
                   '--json': ('XII-value', 'XII-pointer'), '--scratch': ('XII-pointer', 'XII-scratch')}
    if sys.argv[2:] in (['--cross'], ['--check'], ['--postgres'], ['--check-postgres'], ['--postgres64']):
        check = sys.argv[2].startswith('--check')
        pool_size = 64 if sys.argv[2] == '--postgres64' else None
        postgres = sys.argv[2].endswith('postgres') or pool_size is not None
        data = load(out/'rounds.csv', cross=True, check=check, postgres=postgres, pool_size=pool_size)
        if postgres:
            audit_sql(out/'sql.csv', data, check)
        if not check:
            (out/'summary.md').write_text(report(data, cross=True, postgres=postgres, pool_size=pool_size or 16), encoding='utf-8')
            print(out/'summary.md')
        sys.exit(0)
    if len(sys.argv) > 3 or (len(sys.argv) == 3 and sys.argv[2] not in build_pairs):
        raise SystemExit('Expected an output directory and optional --postgres-pair, --pair, --backend, --cpu, --io, --single, --memory, --scope, --adaptive, --json or --scratch')
    pair = bool(sys.argv[2:])
    builds = build_pairs[sys.argv[2]] if pair else ('III', 'IV')
    postgres = builds == ('XI', 'XII')
    data = load(out/'rounds.csv', pair, builds, postgres=postgres)
    if postgres:
        audit_sql(out/'sql.csv', data)
    text = paired(data, builds) if pair else report(data)
    (out/'summary.md').write_text(text, encoding='utf-8')
    print(out/'summary.md')
