"""Rebuild the local, offline performance journal from source measurements."""
import csv
import hashlib
import io
import json
import math
import os
import re
import statistics as st
import tempfile
import sys
from zoneinfo import ZoneInfo
from collections import defaultdict
from datetime import datetime
from pathlib import Path

from tfb import check as updates

TZ = ZoneInfo("Asia/Qostanay")
ROOT = Path(__file__).resolve().parents[2]
DATA = ROOT/'bin/perf'
OUT = ROOT/'benchmarks/history'
BASE = ROOT/'cmd/site/static/docker-m2-20261220.json'
METHODS = {'POST', 'GET', 'PUT', 'PATCH', 'DELETE'}
KEYS = ['time', 'source', 'status', 'power', 'suite', 'profile', 'scenario', 'adapter',
        'clients', 'size', 'round', 'value', 'unit', 'p50_us', 'p99_us', 'p999_us',
        'cpu_us', 'bytes_req', 'allocs_req', 'rss_mib', 'get_p99_us', 'write_p99_us',
        'gate_wait_us', 'pool_wait_us', 'server_cpu_pct', 'client_cpu_pct', 'gc', 'errors']
UNITS = {'ns/op':'ns/op', 'B/op':'bytes_req', 'allocs/op':'allocs_req'}


def read(path):
    return path.read_text(errors='replace') if path.is_file() else ''


def info(path):
    d = path.parent
    log = read(d/'run.log') or read(d/'build.log')
    power = sorted(set(re.findall(r"drawing from '(AC|Battery) Power'", log)))
    stamp = datetime.fromtimestamp(path.stat().st_mtime,TZ).replace(tzinfo=None).isoformat(timespec='seconds')
    return dict(time=stamp, source=str(path.relative_to(ROOT)), power='/'.join(power) or '?')


def published():
    d = json.loads(BASE.read_text())
    if d['meta']['date'] != '2026-12-20':
        raise ValueError('wrong reference date')
    for kind in ('comparison','paired'):
        for case in d[kind]:
            rows = case['rows'] if kind=='comparison' else [dict(case[k], server=k) for k in ('before','after')]
            for r in rows:
                yield dict(time='2026-12-20', source=str(BASE.relative_to(ROOT)), power='Battery',
                           status='published', suite='GET' if kind=='comparison' else 'GET · sweep',
                           profile='monitor · bridge' if kind=='comparison' else 'paired',
                           scenario=case['route'], adapter=r['server'], clients=case['connections'],
                           size=case['requests'], round='median', value=r['rps'], unit='req/s',
                           p50_us=r['p50_us'], p99_us=r['p99_us'],server_cpu_pct=r.get('cpu_pct',''))


def standard(rows):
    names = ['shanraq readhttp','shanraq jethttp','Fiber-v3.7.0','fasthttp-v1.78.0']
    expected = {(str(r),name,k,c) for r in range(1,5) for name in names
                for k in ('json','list') for c in ('8','128')}
    actual = {(x['round'],x['server'],x['route'],x['connections']) for x in rows}
    if len(rows)!=64 or actual!=expected or any(
            x['requests']!='131072' or x['errors']!='0' or
            not all(0<float(x[f])<math.inf for f in ('req_s','p50_us','p99_us','server_cpu_us_per_request'))
            for x in rows):
        raise ValueError('incomplete standard GET run')


def measurements(path):
    meta = info(path)
    d = path.parent
    md = read(d/'summary.md')
    mode = read(d/'mode.txt').strip()
    status = 'measured' if md.strip() else 'diagnostic'
    code = read(d/'exit-status').strip()
    if mode.startswith('--check') or 'smoke' in md[:80].lower():
        status = 'check'
    if (code and code!='0') or (d/'memory-critical').exists():
        status = 'incomplete'
    profile = d.name.split('.')[0]
    with path.open() as f:
        if path.name=='profile-only.csv':
            # Profiling exports may lack the original header.
            keys = 'round server connections method requests req_s p50_us p95_us p99_us p999_us cpu_us bytes_req allocs_req gc rss_mib client_cpu_pct'.split()
            rows = list(csv.DictReader(f, fieldnames=keys))
        else:
            rows = list(csv.DictReader(f))
    if not rows:
        return
    fixed = d.name.startswith('jet-standard.')
    if fixed and status!='incomplete':
        try:
            standard(rows)
            status = 'measured'
        except ValueError:
            status = 'incomplete'
    has_batch = any(y.get('method')=='GET8' for y in rows)
    if any(x.get('errors','0')!='0' for x in rows):
        status='errors'
    pg = (d/'postgres.txt').exists() or (d/'sql.csv').exists()
    if pg and status=='measured' and path.name=='rounds.csv' and not (d/'sql.csv').exists():
        status='incomplete'
    if pg and status=='measured' and path.name=='rounds.csv':
        with (d/'sql.csv').open() as f:
            audit = list(csv.DictReader(f))
        if sorted((x['round'],x['server']) for x in audit)!=sorted({(x['round'],x['server']) for x in rows}) or any(x['remaining']!='0' for x in audit):
            status='incomplete'
    stage = re.search(r'JetHTTP ([IVX]+)\b',md[:80])
    label = stage[1] if stage else ''
    for x in rows:
        if None in x or None in x.values():
            raise ValueError('truncated CSV record')
        a = x.get('server') or x.get('pool') or 'ReadHTTP'
        c = x.get('connections',x.get('workers',''))
        n = x.get('requests','')
        val,unit = x.get('req_s',''),'req/s'
        k = x.get('method', x.get('route',''))
        if 'reads' in x:
            suite,profile,k='Mixed PG','PG16 · pool 64','GET '+('20%' if x['reads']=='1' else '80%')
        elif 'commit_us' in x:
            suite,profile,k,val,unit = 'Commit','PG16','COMMIT',x['commit_us'],'µs'
            x.update(p50_us=x['commit_p50_us'],p99_us=x['commit_p99_us'],p999_us=x['commit_p999_us'])
        elif 'method' in x:
            suite='CRUD · PG' if pg else 'CRUD · RAM'
            profile='PG16' if pg else ('loopback' if has_batch else 'bridge')
            if pg:
                profile+=' · pool '+x.get('pool','16')
                if x.get('acquires'):
                    x['pool_wait_us']=float(x['wait_ns'])/float(x['acquires'])/1000
        elif 'in_window' in x:
            suite='Fixed rate'
            secs=5 if 'target_rps_5s' in x else 1
            n=x.get('target_rps_5s',x.get('target_rps'))
            k+=f' · {n}/s × {secs}s'
            val=float(x['in_window'])/secs
        elif fixed or mode=='standard':
            suite,profile='GET','monitor · bridge'
            k={'json':'/items/42','list':'/items'}[k]
        else:
            suite='HTTP diagnostics'
            if 'series' in x:
                a=x.get('placement',a)+' '+x['series']
            if x.get('build'):
                a+=' '+x['build']
        if not val or not math.isfinite(float(val)):
            raise ValueError('invalid value')
        rec = {**x,**meta,'status':status,'stage':label,'suite':suite,'profile':profile,'scenario':k,
               'adapter':a,'clients':c,'size':n,'value':val,'unit':unit,
               'cpu_us':x.get('cpu_us',x.get('server_cpu_us_per_request',''))}
        if n=='1024' and 'method' in x and status not in ('errors','incomplete'):
            rec['status']='check'
        yield rec


def trace(path):
    with path.open() as f:
        values=defaultdict(list)
        for r in csv.DictReader(f):
            for key,v in r.items():
                if key.endswith('_us'):
                    values[key].append(float(v))
    for k,t in values.items():
        t.sort()
        if t:
            yield dict(**info(path),status='diagnostic',suite='Trace',profile='request samples',
                       scenario=k,adapter=path.parent.name,clients='',size=len(t),round='aggregate',
                       value=st.median(t),unit='µs',p99_us=t[math.ceil(.99*len(t))-1],p999_us=t[math.ceil(.999*len(t))-1])


def micro(path, raw):
    meta=info(path)
    arch='?'
    pkg=''
    for i,line in enumerate(raw.splitlines(),1):
        if line.startswith('goarch: '):
            arch=line[8:]
        if line.startswith('pkg: '):
            pkg=line[5:]
        if not re.match(r'^Benchmark\S+\s+\d+\s+',line):
            continue
        key,count,*rest=line.split()
        metrics={UNITS.get(u,u):v for u,v in zip(rest[1::2],rest[::2])}
        if 'phase1-req/s' in metrics:
            for phase in range(1,4):
                prefix=f'phase{phase}-'
                yield dict(**meta,status='diagnostic',suite='Backpressure',profile=arch,
                           scenario=f'phase {phase}',adapter=key,clients='',size=count,round=i,
                           value=metrics[prefix+'req/s'],unit='req/s',p99_us=metrics[prefix+'p99-us'],
                           peak=metrics.get(prefix+'peak',''),limit=metrics.get(prefix+'limit',''))
        elif 'ns/op' in metrics:
            yield dict(**meta,status='diagnostic',suite='Go micro',profile=arch,scenario=key,
                       adapter=path.name,clients='',size=count,round=i,value=metrics['ns/op'],
                       unit='ns/op',package=pkg,**metrics)


def network(path):
    data=json.loads(read(path))
    for i,x in enumerate(data['Windows'],1):
        yield dict(**info(path),status='diagnostic',suite='Network',profile=data['Platform'],
                   scenario=data['Config']['Protocol'],adapter=data['Edge']['Backend'],
                   clients=data['Config']['Workers'],size=data['Config']['Rate'],round=i,
                   value=x['Verified'],unit='verified',p50_us=x['Total']['P50'],p99_us=x['Total']['P99'],
                   p999_us=x['Total']['P999'],gc=x['GC'],missed=x['Missed'],
                   p95_us=x['Total']['P95'],rtt99_us=x['RTT']['P99'],lag99_us=x['Lag']['P99'],
                   heap_bytes=x['HeapBytes'],live_bytes=x['LiveBytes'],allocated_bytes=x['AllocatedBytes'],
                   goroutines=x['Goroutines'],client_cpu_us=x['ClientCPUUS'],cpu_total_us=x['ServerCPUUS'])


def tfb(path):
    updates.report(path.parent)
    raw=read(path)
    rates,_=updates.parse(raw)
    for count,rate,p99 in zip(updates.LEVELS,rates,re.findall(r'99%\s+([\d.]+(?:us|ms|s))',raw)[2:],strict=True):
        match=re.fullmatch(r'([\d.]+)(us|ms|s)',p99)
        yield dict(**info(path),status='measured',suite='DB Updates',profile='PG17 · wrk',
                   scenario=f'UPDATE × {count}',adapter=path.stem.split('-')[1],clients=512,size='15s',
                   round=path.stem[0],value=rate,unit='req/s',p99_us=float(match[1])*{'us':1,'ms':1000,'s':1e6}[match[2]])


def audit(path):
    meta=info(path)
    with path.open() as f:
        for row in csv.DictReader(f):
            count=int(row['calls']) if 'calls' in row else sum(int(row[k.lower()]) for k in METHODS)
            yield dict(**row,**meta,status='diagnostic',suite='SQL audit',profile='PG16',
                       scenario='COMMIT' if 'calls' in row else 'CRUD',
                       adapter=row.get('server') or row['pool'], clients='',size='',value=count,unit='calls')


def host(path):
    meta=info(path)
    raw=read(path)
    for i,block in enumerate(re.split(r'(?m)(?=^(?:round=.*? )?time=\d{4}-)',raw),1):
        # Split only on sample headers. Process names and unrelated log text stay local.
        header=re.search(r'(?m)^(?:round=(\d+) pool=(\S+) phase=(\S+) )?time=([0-9T:.-]+Z)',block)
        if not header:
            continue
        rec={}
        for k,pattern in {
            'swap_mib':r'used =\s*([\d.]+)M','pressure':r'pressure_level:\s*(\d+)',
            'swap_ins':r'Swapins:\s*(\d+)','swap_outs':r'Swapouts:\s*(\d+)',
            'idle_pct':r'idle=([\d.]+)','disk_mbs':r'disk_MB_s=([\d.]+)',
            'load1m':r'load1m=([\d.]+)','compressed_pages':r'occupied by compressor:\s*(\d+)',
        }.items():
            match=re.search(pattern,block)
            if match:
                rec[k]=float(match[1])
        if 'swap_mib' not in rec:
            continue
        power=re.search(r"drawing from '(AC|Battery) Power'",block)
        stamp=datetime.fromisoformat(header[4].replace('Z','+00:00')).astimezone(TZ)
        yield {**meta,**rec,'time':stamp.replace(tzinfo=None).isoformat(timespec='seconds'),
               'status':'diagnostic','suite':'Host','profile':path.name,
               'scenario':header[3] or 'monitor','adapter':header[2] or 'macOS',
               'power':power[1] if power else meta['power'],'clients':'','size':'',
               'round':header[1] or i,'value':rec['swap_mib'],'unit':'MiB swap'}


def collect():
    records=list(published())
    issues=[]
    seen={}
    files=[*DATA.rglob('*'),ROOT/'bin/habr/shanraq/rounds.csv']
    for f in sorted(files,key=lambda x:x.stat().st_mtime if x.exists() else 0):
        if not f.is_file() or f.is_symlink() or datetime.fromtimestamp(f.stat().st_mtime,TZ).date().isoformat()<'2026-12-20':
            continue
        if f.suffix in {'.go','.sh','.py','.md','.patch','.gz','.out','.pprof','.trace'}:
            continue
        try:
            if f.name=='requests.csv':
                rows=list(trace(f))
            elif f.name in ('sql.csv','commit-audit.csv'):
                rows=list(audit(f))
            elif f.name in ('resources.log','host.txt') and 'pressure_level:' in read(f):
                rows=list(host(f))
            elif f.suffix=='.csv' and f.name not in ('day.csv','header.csv'):
                rows=list(measurements(f))
            elif f.match('typed-edge.*/network-*.json') or f.match('network-edge.*/network-*.json'):
                rows=list(network(f))
            elif f.match('tfb.*/[0-3]-*.log'):
                rows=list(tfb(f))
            elif f.stat().st_size<5000000 and f.suffix!='.json':
                raw=f.read_bytes()
                if b'read_attempts=' in raw and b'kernel_probe_test.go:' in raw:
                    rows=[]
                    for i,line in enumerate(raw.decode(errors='replace').splitlines(),1):
                        if 'kernel_probe_test.go:' in line and 'read_attempts=' in line:
                            x=dict(re.findall(r'(\w+)=(\w+)',line))
                            rows.append(dict(**info(f),**x,status='diagnostic',suite='Kernel I/O',
                                             profile='TCP',scenario=x['mode'],adapter=f.stem,
                                             clients='',size=x['replies'],round=i,
                                             value=int(x['read_attempts'])+int(x['write_attempts']),unit='calls'))
                elif b'Benchmark' in raw:
                    rows=list(micro(f,raw.decode(errors='replace')))
                else:
                    continue
                if not rows:
                    continue
            else:
                continue
            if not rows:
                issues.append(f'{f.relative_to(ROOT)}: empty')
                continue
            h=hashlib.sha256(f.read_bytes()).hexdigest()
            if h in seen and f.name not in ('sql.csv','commit-audit.csv'):
                for x in rows:
                    x.update(status='copy',duplicate_of=seen[h])
            else:
                seen[h]=rows[0]['source']
            records.extend(rows)
        except (ValueError, KeyError, OSError, IndexError, TypeError, csv.Error) as e:
            issues.append(f'{f.relative_to(ROOT)}: {e}')
    return records,issues


def crud_scores(rows):
    groups=defaultdict(list)
    for r in rows:
        if r['suite'].startswith('CRUD') and r['scenario'] in METHODS:
            groups[r['source'],r['adapter'],r['clients'],r['round']].append(r)
    for key,xs in groups.items():
        if len(xs)!=5 or {x['scenario'] for x in xs}!=METHODS or len({x['size'] for x in xs})!=1:
            continue
        r={k:xs[0].get(k,'') for k in ('source','time','status','power','suite','profile','adapter','clients','round','unit','stage')}
        r.update(scenario='CRUD',size=int(xs[0]['size'])*5,value=st.harmonic_mean(float(x['value']) for x in xs))
        if all(x.get('gc','')!='' for x in xs):
            r['gc']=sum(float(x['gc']) for x in xs)
        for k in ['cpu_us','bytes_req','allocs_req','pool_wait_us']:
            if all(x.get(k,'')!='' for x in xs):
                r[k]=st.mean(float(x[k]) for x in xs)
        yield r


def paired_rollups(scores):
    # Only join rounds explicitly paired by a saved two-series experiment.
    by_source=defaultdict(list)
    for r in scores:
        if r['status']=='measured' and r['suite']=='CRUD · RAM':
            by_source[r['source']].append(r)
    for path in sorted(DATA.glob('jet-*/comparison.md')):
        links=re.findall(r'\[Series [12]\]\(\.\./(jet-crud\.\w+)/summary.md\)',read(path))
        if len(set(links))!=2 or len(links)!=2:
            continue
        sources=[str((DATA/name/'rounds.csv').relative_to(ROOT)) for name in links]
        groups=[by_source[s] for s in sources]
        if any(len(g)!=32 for g in groups):
            continue
        def signature(g):
            return {(x['stage'],x['profile'],x['power'],x['clients'],x['size'],x['adapter'],x['round']) for x in g}
        if signature(groups[0])!=signature(groups[1]) or len(signature(groups[0]))!=32:
            continue
        for i,g in enumerate(groups,1):
            for x in g:
                yield dict(x,source=str(path.relative_to(ROOT)),suite='CRUD · 2 series',
                           time=groups[1][0]['time'],round=f"{i}/{x['round']}",inputs=' | '.join(sources))


def controls(stats):
    runs=defaultdict(dict)
    for r in stats:
        if r['status']=='measured' and r['suite'] in ('CRUD · RAM','CRUD · PG','CRUD · 2 series','Mixed PG'):
            runs[r['source'],r['suite'],r['profile'],r['scenario'],r['clients'],r['size']][r['adapter']]=r
    for run in runs.values():
        sample=next(iter(run.values()))
        if 'readhttp' in run:
            control='readhttp'
        elif 'pgx' in run:
            control='pgx'
        elif 'pgx64' in run:
            control='pgx64'
        elif 'pgx80' in run:
            control='pgx80'
        elif len(run)==2 and sample['stage'] in run:
            control=next(name for name in run if name!=sample['stage'])
        else:
            continue
        base=run[control]
        for name,r in run.items():
            if name==control or base['value']<=0 or r['n']!=base['n']:
                continue
            r['control']=control
            r['control_value']=base['value']
            r['vs_control']=round(100*(r['value']/base['value']-1),3)


def summary(rows):
    groups=defaultdict(list)
    for x in rows:
        key=(x['time'] if x['suite']=='Host' else '',)+tuple(x.get(k,'') for k in ('source','suite','profile','scenario','adapter','clients','size','unit','package'))
        groups[key].append(x)
    summaries=[]
    for group in groups.values():
        info=group[0]
        out={k:info.get(k,'') for k in KEYS[:10]+['unit','stage','package','inputs']}
        out['n']=len(group)
        out['rounds']=[(x['round'],round(float(x['value']),4)) for x in group]
        for k in KEYS[11:]+['p95_us','p9999_us','within_10ms','expired','transaction_p99_us','begin_us','insert_us','waits','missed',
                          'returned','remaining','swap_ins','swap_outs','pressure','idle_pct','compressed_pages','disk_mbs','load1m','peak','limit','read_attempts','write_attempts','data_reads','eagain',
                          'rtt99_us','lag99_us','heap_bytes','live_bytes','allocated_bytes','goroutines','client_cpu_us',
                          'server_syscr','server_syscw','server_pause_ns','server_gc','server_ge1ms','client_ge1ms','syscw',
                          'server_throttle_us','client_throttle_us','cpu_total_us','acquire_us']:
            if k!='unit' and all(x.get(k,'')!='' for x in group):
                out[k]=round(st.median(float(x[k]) for x in group),5)
        summaries.append(out)
    summaries.sort(key=lambda x:x['time'])
    bases={(r['suite'],r['profile'],r['scenario'],str(r['clients']),str(r['size']),r['unit']):r
           for r in summaries if r['status']=='published' and r['adapter']=='shanraq readhttp'}
    # A focused two-engine run and a full matrix can share the same
    # request count and CPU placement. Keep their histories separate.
    participants=defaultdict(set)
    for r in summaries:
        participants[r['source']].add(r['adapter'])
    cohorts={k:tuple(sorted(v)) for k,v in participants.items()}
    previous={}
    for r in summaries:
        if r['status'] not in ('measured','published'):
            continue
        k=r['suite'],r['profile'],r['scenario'],str(r['clients']),str(r['size']),r['unit']
        if r['suite']=='GET':
            if k in bases:
                r['dec20']=round(100*(r['value']/bases[k]['value']-1),3)
        # Compare consecutive runs of the same profile only. Diagnostics
        # can change placement, source or driver between identically named runs.
        if r['suite'] in ('GET','Mixed PG','CRUD · PG','CRUD · RAM','Commit'):
            series=k+(r['adapter'],r['power'],r['n'],cohorts[r['source']])
            if series in previous and previous[series]['value']>0:
                r['previous']=round(100*(r['value']/previous[series]['value']-1),3)
                r['previous_source']=previous[series]['source']
            previous[series]=r
    controls(summaries)
    return summaries


def save(path, text):
    with tempfile.NamedTemporaryFile('w',dir=path.parent,delete=False,encoding='utf8') as f:
        f.write(text)
    os.replace(f.name,path)


def table(rows):
    buf=io.StringIO()
    keys=KEYS+sorted({k for x in rows for k in x if k not in KEYS})
    writer=csv.DictWriter(buf,fieldnames=keys)
    writer.writeheader()
    writer.writerows(rows)
    return buf.getvalue()


def report():
    OUT.mkdir(parents=True,exist_ok=True)
    records,issues=collect()
    # Keep prior runs if their temporary Docker output has been cleaned up.
    raw=OUT/'measurements.csv'
    found={x['source'] for x in records}
    if raw.exists():
        with raw.open() as f:
            for x in csv.DictReader(f):
                if x['source'] not in found and not (ROOT/x['source']).exists():
                    records.append({k:v for k,v in x.items() if v!=''})
    records.sort(key=lambda x:x['time'])
    scores=list(crud_scores(records))
    stats=summary(records+scores+list(paired_rollups(scores)))
    payload=json.dumps(stats,ensure_ascii=False,separators=(',',':'),allow_nan=False).replace('<',r'\u003c')
    page=Path(__file__).with_name('journal.html').read_text()
    save(raw,table(records))
    save(OUT/'summary.csv',table([{k:v for k,v in r.items() if k!='rounds'} for r in stats]))
    save(OUT/'issues.txt','\n'.join(issues))
    save(OUT/'index.html',page.replace('DATA_ROWS',payload).replace('RAW_COUNT',str(len(records))).replace('ISSUE_COUNT',str(len(issues))))
    print(f'Benchmark journal: {len(records)} rows, {len(stats)} groups, {len(issues)} import warnings · {OUT}/index.html')
    latest=next((x['source'] for x in reversed(stats) if x['status']=='measured'),None)
    for x in stats:
        if x['source']==latest and 'vs_control' in x and x['scenario'] in ('CRUD','GET 20%','GET 80%'):
            print(f"{x['suite']} {x['scenario']} c={x['clients']} {x['adapter']} · {x['value']:,.0f}/s · "
                  f"{x['vs_control']:+.2f}% vs {x['control']}")
    if issues:
        print(*issues,sep='\n')


if __name__=='__main__':
    if len(sys.argv)==3 and sys.argv[1]=='--validate-standard':
        with open(sys.argv[2]) as f:
            standard(list(csv.DictReader(f)))
    else:
        report()
