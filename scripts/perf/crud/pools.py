"""JetHTTP PostgreSQL pool sweep. Keep explicit transactions separate."""
import csv
import math
import re
from pathlib import Path
from statistics import median, mean
import sys

from report import audit_sql, metrics, pool_metrics, METHODS, LEVELS

SIZES = (8, 16, 32)
ORDER = [(8, 16, 32), (32, 16, 8), (16, 32, 8), (8, 32, 16), (32, 8, 16), (16, 8, 32)]
PROFILES = (16, 24, 32, 48, 64, 'auto')
SCALING = [tuple(PROFILES[(i+j) % 6] for j in (0,1,5,2,4,3)) for i in range(6)]
QUERIES = ('pgx', 'binary')
QUERY_ORDER = [QUERIES if i % 4 in (0, 3) else QUERIES[::-1] for i in range(8)]
READ_PROFILES = ('pgx64', 'binary64', 'read64', 'read80')
GRID_PROFILES = ('pgx64', 'binary64', 'binary80', 'pgx80')
READ_POOLS = {name: int(name[-2:]) for name in READ_PROFILES + GRID_PROFILES}
PHASES = ['POST', 'GET', 'GET8', 'PUT', 'PATCH', 'DELETE']


def rows(path):
    with path.open() as f:
        for row in csv.DictReader(f):
            if None in row or None in row.values():
                raise ValueError(f'incomplete row in {path.name}')
            yield row


def profile(name):
    return name if name in ('auto', *QUERIES, *READ_POOLS) else int(name)


def schedule_for(scaling, query, read):
    if read:
        return [tuple(read[(j+i//2+2*(i%2)) % 4] for j in (0, 1, 3, 2)) for i in range(8)]
    return QUERY_ORDER if query else SCALING if scaling else ORDER


def load(folder, check=False, scaling=False, query=False, read=()):
    orders = schedule_for(scaling, query, read)
    query = query or bool(read)
    if query:
        settings = (folder/'postgres.txt').read_text().splitlines()
        if any(f'{key}|on' not in settings for key in ('synchronous_commit','fsync','full_page_writes')):
            raise ValueError('missing synchronous PostgreSQL settings')
    n = 1024 if check else 16384
    runs = [(i, size) for i, order in enumerate(orders[:1] if check else orders) for size in order]
    schedule = [(i, size, level) for i, size in runs for level in (LEVELS[::-1] if i % 2 else LEVELS)]
    data, commits = {}, {}
    for row in rows(folder/'rounds.csv'):
        i, size, level = int(row['round']), profile(row['server']), int(row['connections'])
        key = (i, size, level, row['method'])
        if read and size not in read:
            raise ValueError(f'unexpected read profile {size}')
        ceiling = READ_POOLS[size] if read else (64 if query or size == 'auto' else size)
        low = 16 if size == 'auto' else ceiling
        if not scaling and not query and 'open_before' not in row and 'open_after' not in row:
            # Older XIII captures only recorded the fixed limit.
            row.update(open_before=ceiling, open_after=ceiling)
        if key in data or row['server'] != str(size) or int(row['requests']) != n or 'syscw' not in row:
            raise ValueError(f'invalid pool counters {key}')
        data[key] = dict(metrics(row, key), **pool_metrics(row, key, low, ceiling))
    if list(data) != [(*key, verb) for key in schedule for verb in PHASES]:
        raise ValueError('unexpected pool schedule')
    audit_sql(folder/'sql.csv', data, check)
    for row in rows(folder/'commits.csv'):
        key = (int(row['round']), profile(row['pool']), int(row['workers']))
        first = 128 if key[0] % 2 else 8
        m = {k: float(row[k]) for k in ('acquire_us', 'begin_us', 'insert_us', 'commit_us',
                                         'commit_p50_us', 'commit_p99_us', 'commit_p999_us')}
        if query:
            m['transaction_p99_us'] = float(row['transaction_p99_us'])
            if m['transaction_p99_us'] < m['commit_p99_us']:
                raise ValueError('transaction shorter than commit')
        if (key in commits or int(row['requests']) != n or
                int(row['rows']) != (n+1024)*(1 if key[2] == first else 2) or
                any(not math.isfinite(x) or x <= 0 for x in m.values()) or
                not m['commit_p50_us'] <= m['commit_p99_us'] <= m['commit_p999_us']):
            raise ValueError(f'invalid explicit transactions {key}')
        commits[key] = m
    if list(commits) != schedule:
        raise ValueError('unexpected commit schedule')
    total = 2*(n+1024)
    with (folder/'commit-audit.csv').open() as f:
        expected = [['round','pool','calls','returned','remaining']]
        expected += [list(map(str,(i, size, total, total, total))) for i,size in runs]
        if list(csv.reader(f)) != expected:
            raise ValueError('explicit transaction audit failed')
    return data, commits


def read_comparison(data, level, profiles, rounds):
    lines = ['', '### Single GET diagnostics', '',
             'Each row compares two profiles within the same round. Deltas are medians of paired '
             'differences. Rate changes use percentages. A negative time or byte delta is a reduction. '
             'A uses server CPUs 0–1 and tests 8 clients first. B uses server CPUs 4–5 and tests 128 first. '
             'Order and placement change together, so their effects cannot be separated.', '',
             '|Comparison|GET rate|Wins|A rate|B rate|p99 µs|Wait µs/req|CPU µs/req|B/req|Allocations/req|',
             '|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|']
    comparisons = list(zip(profiles, profiles[1:]))
    if profiles == GRID_PROFILES:
        comparisons = [('pgx64', 'pgx80'), ('binary64', 'binary80'),
                       ('pgx64', 'binary64'), ('pgx80', 'binary80')]
    for ref, candidate in comparisons:
        pairs = [(data[i, ref, level, 'GET'], data[i, candidate, level, 'GET']) for i in rounds]
        changes = [100*(b['req_s']/a['req_s']-1) for a, b in pairs]
        costs = [median(b[k]-a[k] for a, b in pairs)
                 for k in ('p99_us', 'wait', 'cpu_us', 'bytes_req', 'allocs_req')]
        lines.append(f'|{ref} → {candidate}|{median(changes):+.2f}%|{sum(x > 0 for x in changes)}/{len(changes)}|'
                     f'{median(changes[::2]):+.2f}%|{median(changes[1::2]):+.2f}%|'
                     + '|'.join(f'{x:+.3f}' for x in costs) + '|')
    return lines


def report(data, commits, scaling=False, query=False, read=()):
    sizes = PROFILES if scaling else SIZES
    stage = 'XIV' if scaling else 'XIII'
    design = ('Six balanced orders of five fixed pools and an elastic pgx pool (16–64, idle timeout 1 s). '
              if scaling else 'Six permutations of three preconnected pgx pools. ')
    lines = [f'# JetHTTP {stage} · PostgreSQL pool sizes', '',
             'One Docker host, JetHTTP with BatchReads off. ' + design +
             'Every HTTP method runs in its own phase with 16,384 timed requests. '
             'Equal-count rates exclude GET8. The reference is the 16-connection pool in this run. '
             'Changes compare medians. Wins compare rates within each round.', '',
             '[HTTP](rounds.csv) · [SQL audit](sql.csv) · [Transactions](commits.csv) · '
             '[Transaction audit](commit-audit.csv) · [PostgreSQL](postgres.txt) · [Versions](modules.txt)', '']
    if query:
        sizes = QUERIES
        lines[:4] = ['# JetHTTP XV · PostgreSQL query execution', '',
            'Eight paired rounds on one Docker host. Each uses JetHTTP with BatchReads off, 64 warm pgx '
            'connections and synchronous commit. pgx uses QueryRow/Exec. binary uses named prepared statements '
            'and fixed-schema binary parameters and results through pgconn. Each phase measures 16,384 requests. '
            'Scores are medians of equal-count CRUD rates excluding GET8. Wins compare paired rounds.', '']
    reference = 'pgx' if query else 16
    rounds = range(len(schedule_for(scaling, query, read)))
    if read:
        sizes = read
        reference = sizes[0]
        query = True
        detail = ('Both execution paths use pools of 64 and 80 connections. ' if read == GRID_PROFILES else
                  'read64 reuses a four-byte GET parameter on each connection. read80 raises the pool to 80. ')
        title = 'PostgreSQL pool size by query API' if read == GRID_PROFILES else 'PostgreSQL read path and connection pool'
        lines[:4] = [f'# JetHTTP XVI · {title}', '',
            'Eight balanced rounds on one Docker host, BatchReads off and synchronous commit on. '
            'Each phase measures 16,384 requests. pgx64 uses QueryRow/Exec. binary64 uses named binary statements. '
            f'{detail}All reads hit PostgreSQL. The CRUD score excludes the separate GET8 phase. '
            'Changes compare medians with pgx64. Wins count faster CRUD rates in the same round.', '']
    for level in LEVELS:
        lines += [f'## {level} active HTTP connections', '',
                  'Rates use the median of round-wise harmonic means. Other columns use the median of round-wise '
                  'averages across the five phases. Wait is the empty-pool acquire time divided by all requests. '
                  'CPU and allocated bytes cover the Go server including pgx.', '',
                  f'|Profile|CRUD/s|Range|Change|Wins vs {reference}|Blocked %|Wait µs/req|CPU µs/req|B/req|',
                  '|---:|---:|---:|---:|---:|---:|---:|---:|---:|']
        def rates(size):
            return [5/sum(1/data[i,size,level,v]['req_s'] for v in METHODS) for i in rounds]
        control = rates(reference)
        for size in sizes:
            scores = rates(size)
            change = 100*(median(scores)/median(control)-1)
            wins = sum(a > b for a,b in zip(scores,control))
            def cost(k):
                return median(mean(data[i,size,level,v][k] for v in METHODS) for i in rounds)
            label = f'{wins}/{len(rounds)}' if size != reference else '—'
            lines.append(f'|{size}|{median(scores):,.1f}|{min(scores):,.0f}–{max(scores):,.0f}|{change:+.2f}%|{label}|'
                         f'{cost("blocked"):.2f}|{cost("wait"):.2f}|{cost("cpu_us"):.3f}|{cost("bytes_req"):,.2f}|')
        if scaling:
            samples = [x for (i,s,c,v),m in data.items() if s == 'auto' and c == level for x in m['opened']]
            lines += ['', f'Elastic pool size at HTTP phase boundaries ranged from {min(samples)} to {max(samples)}. '
                      'Both concurrency levels share a process, so the second level may inherit warm connections.']
        lines += ['', '### HTTP server resources', '',
                  'CPU is process CPU time divided by wall time over five CRUD phases. '
                  '100% means one fully used virtual CPU. RSS is the largest end-of-phase reading '
                  'per round. Both values are medians across rounds. Neither includes the client, '
                  'PostgreSQL or Docker VM overhead.', '',
                  '|Profile|CPU %|Sampled RSS MiB|Allocations/req|', '|---:|---:|---:|---:|']
        for size in sizes:
            def peak(i):
                return max(data[i,size,level,v]['rss_mib'] for v in METHODS)
            def average(i, metric):
                return mean(data[i,size,level,v][metric] for v in METHODS)
            utilization = median(rate*average(i, 'cpu_us')/10000 for i, rate in enumerate(rates(size)))
            rss = median(peak(i) for i in rounds)
            allocs = median(average(i, 'allocs_req') for i in rounds)
            lines.append(f'|{size}|{utilization:.2f}|{rss:.2f}|{allocs:.3f}|')
        lines += ['', 'Window medians. Acquire includes both immediate and delayed acquisitions. '
                  'Each p99.9 has about 16 observations in its upper tail.', '',
                  '|Method|Profile|Req/s|Acquire µs/req|Wait µs/req|Blocked %|p50 µs|p99 µs|p99.9 µs|',
                  '|---|---:|---:|---:|---:|---:|---:|---:|---:|']
        for v in METHODS+['GET8']:
            for size in sizes:
                values = [median(data[i,size,level,v][k] for i in rounds)
                          for k in ('req_s','acquire','wait','blocked','p50_us','p99_us','p999_us')]
                lines.append(f'|{v}|{size}|'+'|'.join(f'{x:,.2f}' for x in values)+'|')
        if read:
            lines += read_comparison(data, level, sizes, rounds)
        lines += ['', f'### Explicit transactions with {level} workers', '',
                  'Independent pgx workload without HTTP. Each worker waits for BEGIN, INSERT RETURNING and COMMIT '
                  'separately. Means and percentiles are medians across rounds. COMMIT includes the network round trip '
                  'and scheduling. These timings cannot be subtracted from HTTP autocommit latency.', '',
                  '|Profile|Acquire µs|BEGIN µs|INSERT µs|COMMIT µs|COMMIT p50 µs|COMMIT p99 µs|COMMIT p99.9 µs|',
                  '|---:|---:|---:|---:|---:|---:|---:|---:|']
        if query:
            lines[-2] += 'Transaction p99 µs|'
            lines[-1] += '---:|'
        for size in sizes:
            values = [median(commits[i,size,level][k] for i in rounds) for k in commits[0,size,level]]
            lines.append(f'|{size}|'+'|'.join(f'{x:,.2f}' for x in values)+'|')
        lines += ['']
    return '\n'.join(lines)


def host_summary(path, scaling=False, query=False, read=()):
    if not path.is_file():
        return ''
    raw = path.read_text()
    expected = [(str(i), str(size), phase) for i, order in enumerate(schedule_for(scaling, query, read)) for size in order
                for phase in ('start','http','commit')]
    labels = re.findall(r'^round=(\d+) pool=(\w+) phase=(\w+)', raw, re.M)
    page_sizes = re.findall(r'page size of (\d+) bytes', raw)
    counters = [list(map(int, re.findall(rf'^{name}:\s+(\d+)\.', raw, re.M)))
                for name in ('Swapins','Swapouts')]
    if (labels != expected or len(set(page_sizes)) != 1 or len(page_sizes) != len(expected)
            or any(len(seq) != len(expected) or sorted(seq) != seq for seq in counters)):
        return '\n[Host samples](host.txt) are incomplete or inconsistent. Swap deltas unavailable.\n'
    pages_in, pages_out = [seq[-1]-seq[0] for seq in counters]
    return (f'\n## macOS host\n\nAcross {len(labels)} [system-wide samples](host.txt), '
            f'Swapins increased by {pages_in:,} pages and Swapouts by {pages_out:,} pages '
            f'({int(page_sizes[0]):,} bytes/page). This includes unrelated applications '
            'and gaps between runs. No per-process attribution is possible.\n')


if __name__ == '__main__':
    out = Path(sys.argv[1])
    mode = sys.argv[2]
    if mode not in ('--check-pools', '--pools', '--scaling', '--check-scaling', '--query', '--check-query', '--read', '--check-read', '--read-grid', '--check-read-grid'):
        raise SystemExit('expected pool sweep or scaling mode')
    scaling = mode.endswith('scaling')
    query = mode.endswith('query')
    read = GRID_PROFILES if mode.endswith('read-grid') else READ_PROFILES if mode.endswith('read') else ()
    data, commits = load(out, mode.startswith('--check'), scaling, query, read)
    if not mode.startswith('--check'):
        (out/'summary.md').write_text(report(data, commits, scaling, query, read) + host_summary(out/"host.txt", scaling, query, read), encoding='utf-8')
        print(out/'summary.md')
