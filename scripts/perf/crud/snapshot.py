"""Rebuild the December 22 JetHTTP tables from the two archived runs."""
from pathlib import Path
from statistics import median
import report

ROOT = Path(__file__).resolve().parents[3]
SOURCE = ROOT / 'docs/benchmarks/jethttp-iv'


def score(data, server, level, rounds):
    return median(len(report.METHODS) / sum(1/data[i,server,level,v]['req_s']
                  for v in report.METHODS) for i in range(rounds))


def table(title, headers, rows, opened=False):
    lines = ['  <details open>' if opened else '  <details>', f'    <summary>{title}</summary>',
             f'    <div class="network-table" tabindex="0" role="region" aria-label="{title}">',
             '    <table class="docker-grid"><thead><tr>' +
             ''.join(f'<th scope="col">{h}</th>' for h in headers) + '</tr></thead><tbody>']
    for label, main, *values in rows:
        assert len(values) == len(headers)-2
        cells = ''.join(f'<td data-label="{h}">{x}</td>' for h,x in zip(headers[2:],values))
        lines.append(f'      <tr><th scope="row">{label}</th><td><strong>{main}</strong></td>{cells}</tr>')
    lines += ['    </tbody></table></div>', '  </details>']
    return '\n'.join(lines)


def render():
    pair = report.load(SOURCE/'paired.csv', pair=True)
    cross = report.load(SOURCE/'comparison.csv')
    rows = []
    for n in report.LEVELS:
        old,new = (score(pair,s,n,8) for s in ('III','IV'))
        rows.append((f'{n} connections', f'{new:,.0f} req/s', f'{old:,.0f}', f'{100*(new/old-1):+.2f}%', '8'))
    parts = ['{{define "jet-tables"}}',
             table('JetHTTP III vs IV · equal counts per method',
                   ['Load','IV','III req/s','Change','Pairs'],rows,True)]
    for n in reversed(report.LEVELS):
        rows = []
        for v in report.METHODS:
            def m(s,k):
                return median(pair[i,s,n,v][k] for i in range(8))
            rows.append((v, f'{m("IV","req_s"):,.0f} req/s',
                         f'{m("IV","bytes_req"):.0f}', f'{m("III","p999_us")/1000:.3f}',
                         f'{m("IV","p999_us")/1000:.3f}'))
        parts.append(table(f'Memory and tail latency · {n} connections',
                           ['Method','IV','IV B/req','III p99.9 ms','IV p99.9 ms'],rows))
    rows = []
    for name,label in report.NAMES.items():
        rates = [score(cross,name,n,4) for n in report.LEVELS]
        rounds = [len(report.METHODS)/sum(1/cross[i,name,128,v]['req_s'] for v in report.METHODS) for i in range(4)]
        rows.append((label,f'{rates[1]:,.0f} req/s',f'{rates[0]:,.0f}',f'{min(rounds):,.0f}',f'{max(rounds):,.0f}'))
    rows.sort(key=lambda r: int(r[1].split()[0].replace(',','')),reverse=True)
    parts.append(table('Ten servers · separate four-round comparison',
                       ['Server','128 connections','8 conn. req/s','128 min','128 max'],rows))
    return '\n'.join(parts + ['{{end}}',''])


if __name__ == '__main__':
    print(render(),end='')
