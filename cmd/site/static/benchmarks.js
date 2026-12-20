(() => {
  const controls = document.querySelector('#bench-controls');
  const workload = document.querySelector('#workload');
  const workers = document.querySelector('#workers');
  const metric = document.querySelector('#metric');
  const status = document.querySelector('#bench-status');
  const chart = document.querySelector('#bench-chart');
  const note = document.querySelector('#bench-note');
  const meta = document.querySelector('#bench-meta');
  const modes = controls.querySelectorAll('button');
  const metrics = {
    warm: {
      rps: ['Throughput', 'req/s', 'Completed requests divided by elapsed time.'],
      p50_us: ['p50 latency', 'µs', 'Half of the requests finished within this time in a given round.'],
      p95_us: ['p95 latency', 'µs', '95% of requests finished within this time in a given round.'],
      p99_us: ['p99 latency', 'µs', '99% of requests finished within this time in a given round.'],
      bytes: ['Bytes allocated', 'B/req', 'Average bytes allocated by the server per request, including HTTP overhead.'],
      allocs: ['Allocations', 'alloc/req', 'Average number of server heap allocations per request.']
    },
    cold: {
      first_us: ['First request', 'µs', 'First request to a fresh server, including connection setup and response validation.'],
      launch_us: ['Launch to response', 'ms', 'Process launch through the first verified response, including shared binary initialization.']
    }
  };
  const params = new URLSearchParams(location.search);
  const matchedSamples = ['monitored', 'basic'];
  const matched = data => data.contract === 'matched-get-id-v3';
  // Matched reports and older archives use different keys for the same engines.
  const hasReadHTTP = data => data.cold.some(g => g.server === 'Shanraq-Read');
  const nativeKey = data => matched(data) ? 'Shanraq' : 'Shanraq-Read';
  const comparisonKey = data => matched(data) ? 'Shanraq (net/http)' : hasReadHTTP(data) ? 'Shanraq' : null;
  const samples = [...matchedSamples, 'current', 'dec16', 'peak', 'latest', 'ci', 'm2-first', 'm2'];
  const sample = samples.find(id => id === params.get('sample')) || (['all', 'best'].includes(params.get('run')) ? 'current' : 'monitored');
  const reportURL = sample === 'ci' ? '/static/benchmarks.json'
    : '/static/benchmarks-' + (sample === 'latest' ? 'peak' : sample) + '.json';
  const download = document.querySelector('#bench-download');
  download.href = reportURL;
  if (sample === 'latest' || sample === 'current') download.lastChild.textContent = 'Download all six runs';
  document.querySelector('#bench-' + sample).setAttribute('aria-current', 'page');
  if (['current', 'dec16', 'peak', 'latest', 'm2-first', 'm2'].includes(sample)) document.querySelector('.bench-archive').open = true;
  let mode = params.get('mode') === 'cold' ? 'cold' : 'warm';
  const restore = document.querySelector('#restore-report');
  const fileStatus = document.querySelector('#bench-file-status');
  const input = document.querySelector('#local-report');
  const seriesControl = document.querySelector('#bench-series');
  let report, published, fullSeries;
  if (sample === 'current') params.set('sample', sample);
  else if (!matchedSamples.includes(sample) || params.get('run') !== 'peaks') params.delete('run');

  function median(sorted) {
    const mid = Math.floor(sorted.length / 2);
    return (sorted[mid] + sorted[sorted.length - 1 - mid]) / 2;
  }

  function el(tag, text, className) {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (className) node.className = className;
    return node;
  }

  function selectMode() {
    for (const button of modes) button.setAttribute('aria-pressed', button.value === mode);
    workers.disabled = mode === 'cold';
    const levels = matched(report) ? ['1', '8', '32', '128'] : ['1', '8'];
    workers.replaceChildren(...levels.map(n => new Option(n, n)));
    const chosen = params.get('workers');
    workers.value = mode === 'cold' ? '1' : levels.includes(chosen) ? chosen : '8';
    metric.replaceChildren(...Object.entries(metrics[mode]).map(([key, [title]]) => new Option(title, key)));
    if (Object.hasOwn(metrics[mode], params.get('metric'))) metric.value = params.get('metric');
  }

  function draw(updateURL = true) {
    const key = metric.value;
    const [title, unit, explanation] = metrics[mode][key];
    const cold = mode === 'cold';
    const higher = key === 'rps';
    const peaks = report === fullSeries && (matched(report) ? params.get('run') === 'peaks' : params.get('run') !== 'all');
    const statistic = peaks ? (higher ? 'Peak' : 'Lowest') : 'Median';
    seriesControl.querySelector('[value="peaks"]').textContent = higher ? 'Peaks' : 'Lowest values';
    const count = report.cold[0].first_us.length;
    const format = new Intl.NumberFormat('en-US', {maximumFractionDigits: higher ? 0 : 2}).format;
    const rows = (cold ? report.cold : report.groups)
      .filter(g => g.route === workload.value && (cold || g.workers === Number(workers.value)))
      .map(g => {
        const values = (cold ? g[key] : g.runs.map(r => r[key])).map(x => key === 'launch_us' ? x / 1000 : x);
        const sorted = [...values].sort((a, b) => a - b);
        const middle = median(sorted);
        const score = peaks ? (higher ? sorted.at(-1) : sorted[0]) : middle;
        return {server: g.server, values, low: sorted[0], high: sorted.at(-1), score, middle};
      });
    // Keep the diagnostic sample out of both the ranking and the bar scale.
    const comparison = rows.find(row => row.server === comparisonKey(report));
    const ranked = rows.filter(row => row !== comparison);
    ranked.sort((a, b) => higher ? b.score - a.score : a.score - b.score);
    const max = Math.max(...ranked.map(row => row.score));
    function rounds(values, low, high) {
      const runs = el('ol');
      values.forEach((v, i) => {
        const li = el('li');
        const run = report.series ? 'Run ' + (report.start + Math.floor(i / 7)) + ' · ' : '';
        const edge = low === high ? '' : v === low ? ' · min' : v === high ? ' · max' : '';
        li.append(el('small', run + 'Round ' + (1 + (report.series ? i % 7 : i))), el(edge ? 'strong' : 'span', format(v) + ' ' + unit + edge));
        runs.append(li);
      });
      return runs;
    }
    const heading = el('div', undefined, 'bench-grid bench-heading');
    heading.append(el('span', 'Server'), el('span', title), el('span', statistic + ' · ' + unit),
      el('span', peaks ? 'Median · ' + unit : 'Min – max'));
    chart.replaceChildren(heading);
    for (const {server, score, middle, low, high, values} of ranked) {
      const [base, version] = server.split('-v');
      const engineName = server === nativeKey(report) ? 'readhttp' : server === 'Shanraq' ? 'net/http' : null;
      const name = {'net-http': 'net/http', 'Goravel-Gin': 'Goravel · Gin', 'Laravel-Go': 'Laravel Go'}[base] || base;
      const label = el('span', engineName ? 'Shanraq' : name, 'bench-name');
      label.append(el('small', engineName || (version ? 'v' + version : report.go)));
      const details = el('details');
      const summary = el('summary', undefined, 'bench-grid');
      const bar = el('progress');
      bar.setAttribute('aria-hidden', 'true');
      bar.max = max;
      bar.value = score;
      const result = el('strong', format(score));
      const range = el('span', peaks ? format(middle) : format(low) + ' – ' + format(high), 'bench-range');
      range.prepend(el('span', peaks ? 'Median · ' : 'Min – max · ', 'bench-mobile'));
      if (peaks) {
        const index = values.indexOf(score);
        result.append(el('small', report.series
          ? 'Run ' + (report.start + Math.floor(index / 7)) + ' · Round ' + (1 + index % 7)
          : 'Round ' + (1 + index)));
      }
      summary.append(label, bar, result, range);
      details.append(summary, rounds(values, low, high));
      chart.append(details);
    }
    const diagnostic = document.querySelector('#bench-comparison');
    diagnostic.hidden = !comparison;
    document.querySelector('#bench-dispatch').hidden = !matched(report);
    if (comparison) {
      const native = ranked.find(row => row.server === nativeKey(report));
      diagnostic.querySelector('summary').textContent = matched(report)
        ? 'Compare HTTP engines' : 'Compare HTTP engines · archive';
      diagnostic.querySelector('p').textContent = statistic + ' · ' + title + ' · ' + unit +
        (peaks ? ' · Median in parentheses' : ' · Min – max in parentheses');
      function engine(name, row) {
        const details = el('details');
        const summary = el('summary');
        const spread = peaks ? format(row.middle) : format(row.low) + '–' + format(row.high);
        summary.append(name, el('strong', format(row.score)), el('small', '(' + spread + ')'));
        details.append(summary, rounds(row.values, row.low, row.high));
        return details;
      }
      diagnostic.querySelector('div').replaceChildren(
        engine('shanraq readhttp', native), engine('shanraq net/http', comparison));
    }
    status.textContent = (higher ? 'Higher' : 'Lower') + ' is better · ' + explanation +
      (peaks ? ' Each row shows its own best round. The median covers all ' + count + ' rounds.' : ' Ranked by median.') +
      ' Expand a row to inspect every round.';
    note.textContent = count + (cold ? ' fresh processes per server and route · 1 first request per process' :
      ' rounds per server · 500 warmup requests + 10,000 timed requests per round');
    params.set('mode', mode);
    params.set('route', workload.value);
    if (!cold) params.set('workers', workers.value);
    params.set('metric', key);
    params.delete('backend');
    const settings = new URLSearchParams(params);
    settings.delete('run');
    for (const id of samples) {
      if (id === 'monitored') settings.delete('sample');
      else settings.set('sample', id);
      if (matched(report) && matchedSamples.includes(id) && peaks) settings.set('run', 'peaks');
      else settings.delete('run');
      document.querySelector('#bench-' + id).href = '/benchmarks?' + settings + '#loopback';
    }
    if (updateURL && report === published) history.replaceState(null, '', '?' + params + location.hash);
  }

  // Only display reports from the same protocol and version matrix.
  function validate(data) {
    const valid = n => Number.isFinite(n) && n > 0;
    if (Object.hasOwn(data, 'series') || data.framework !== data.revision || data.requests !== 10000 || data.warmup !== 500 || data.procs !== 2 ||
        !Number.isInteger(data.cpus) || !valid(data.cpus) || !Number.isFinite(Date.parse(data.date)) || !/^[0-9a-f]{40}$/.test(data.revision) || typeof data.run !== 'string' ||
        ![data.date, data.cpu, data.go, data.platform].every(v => typeof v === 'string' && v.length <= 150)) throw Error();
    if (data.contract !== undefined && !matched(data)) throw Error();
    if (matched(data) && (!matchedSamples.includes(data.profile) || data.cold.length !== 18)) throw Error();
    const levels = matched(data) ? [1, 8, 32, 128] : [1, 8];
    const rounds = matched(data) ? 36 : 7;
    const servers = data.cold.length === 6
      ? ['Shanraq', 'Fiber-v3.7.0', 'Shanraq-Read']
      : ['Shanraq', matched(data) ? 'net/http' : 'net-http', 'Chi-v5.5.0', 'Gin-v1.12.0', 'Echo-v5.5.0', 'Fiber-v3.7.0', 'Goravel-Gin-v1.18.1'];
    if (data.cold.length >= 16) servers.push('Laravel-Go-v0.3.0');
    if (data.cold.length === 18) servers.push(matched(data) ? 'Shanraq (net/http)' : 'Shanraq-Read');
    for (const section of ['cold', 'groups']) {
      const cold = section === 'cold';
      const groups = data[section];
      if (!Array.isArray(groups) || groups.length !== servers.length * 2 * (cold ? 1 : levels.length)) throw Error();
      const seen = new Set();
      for (const g of groups) {
        const key = JSON.stringify([g.server, g.route, g.workers]);
        if (seen.has(key) || !servers.includes(g.server) || !['/items/42', '/items'].includes(g.route) ||
            (cold ? g.workers !== undefined : !levels.includes(g.workers))) throw Error();
        seen.add(key);
        if (cold) {
          for (const k of Object.keys(metrics.cold)) {
            if (!Array.isArray(g[k]) || g[k].length !== rounds || !g[k].every(valid)) throw Error();
          }
          if (g.first_us.some((v, i) => v > g.launch_us[i])) throw Error();
        } else if (!Array.isArray(g.runs) || g.runs.length !== rounds || g.runs.some(r =>
          !Object.keys(metrics.warm).every(k => valid(r[k])) || r.p50_us > r.p95_us || r.p95_us > r.p99_us)) throw Error();
      }
    }
  }

  // Keep the original round order so every peak can be traced to its source.
  function prepare(raw, latest = false) {
    if (!Array.isArray(raw)) {
      validate(raw);
      return raw;
    }
    if (![3, 4, 6].includes(raw.length)) throw Error();
    const first = raw[0];
    const revisions = new Set(raw.map(r => r.revision));
    const equivalent = ['a6b0323cb264ce41e5a161ce3a125ec885e7b049', '13786a9e4002813e677154af1b56f695abf4f509'];
    if (revisions.size > 1 && ![...revisions].every(v => equivalent.includes(v))) throw Error();
    raw.forEach((r, i) => {
      validate(r);
      if (matched(r) || r.run || r.cold.length !== 18 || ['go', 'cpu', 'cpus', 'platform'].some(k => r[k] !== first[k]) ||
          (i && Date.parse(r.date) <= Date.parse(raw[i - 1].date))) throw Error();
    });
    const series = latest ? raw.slice(-4) : raw;
    return combine(series, raw.length - series.length + 1);
  }

  function combine(series, start) {
    const first = series[0];
    const data = {...first, series, start};
    for (const section of ['cold', 'groups']) {
      data[section] = first[section].map(group => {
        const rows = series.map(r => r[section].find(g =>
          g.server === group.server && g.route === group.route && g.workers === group.workers));
        const result = {...group};
        for (const key of section === 'cold' ? ['first_us', 'launch_us'] : ['runs']) {
          result[key] = rows.flatMap(g => g[key]);
        }
        return result;
      });
    }
    return data;
  }

  // Keep all rows on the same run, regardless of the active route or metric.
  function setupSeries(data) {
    fullSeries = data;
    const buttons = seriesControl.querySelectorAll('button');
    let featured;
    const select = (choice, update) => {
      published = choice === 'best' ? featured : data;
      for (const button of buttons) button.setAttribute('aria-pressed', button.value === choice);
      if (choice === (matched(data) ? 'all' : 'peaks')) params.delete('run');
      else params.set('run', choice);
      show(published);
      if (update) history.replaceState(null, '', '?' + params + location.hash);
    };
    const requested = params.get('run');
    const bestButton = seriesControl.querySelector('[value="best"]');
    bestButton.hidden = matched(data);
    for (const button of buttons) button.onclick = () => select(button.value, true);
    if (matched(data)) {
      select(requested === 'peaks' ? 'peaks' : 'all', false);
      return;
    }
    const rates = data.series.map(run => {
      const group = run.groups.find(g => g.server === 'Shanraq' && g.route === '/items/42' && g.workers === 8);
      return median(group.runs.map(r => r.rps).sort((a, b) => a - b));
    });
    const best = rates.indexOf(Math.max(...rates));
    featured = combine([data.series[best]], best + 1);
    bestButton.textContent = 'Archived run · ' + (best + 1);
    select(requested === 'all' || requested === 'best' ? requested : 'peaks', false);
  }

  const command = document.querySelector('#bench-command');
  function reproduce(data) {
    const lines = ['git clone https://github.com/DauletBai/shanraq.com', 'cd shanraq.com'];
    let previous;
    for (const [i, r] of (data.series || [data]).entries()) {
      if (r.revision !== previous) lines.push('git checkout ' + r.revision);
      lines.push(matched(r) ? 'make perf-native' : r.cold.length === 6 ? 'make perf-fiber' : 'make perf-independent');
      if (data.series) lines.push('cp bin/perf/independent.json bin/perf/run-' + (data.start + i) + '.json');
      previous = r.revision;
    }
    return lines.join(' &&\n');
  }

  function show(data) {
    const local = data !== published;
    restore.hidden = !local;
    download.hidden = local;
    meta.replaceChildren();
    report = data;
    seriesControl.hidden = local || !fullSeries;
    command.textContent = reproduce(local ? data : fullSeries || data);
    document.querySelector('#bench-read').hidden = !hasReadHTTP(data);
    document.querySelector('#bench-others').hidden = data.cold.length === 6;
    document.querySelector('#bench-history').hidden = local;
    const comparison = data.cold.some(g => g.server === comparisonKey(data));
    const total = data.cold.length / 2 - Number(comparison);
    document.querySelector('#bench-source').textContent = data.platform + ' · ' + total + ' servers' +
      (comparison ? ' + 1 transport check' : '') + ' · ' +
      data.cold[0].first_us.length + ' rounds per scenario';
    const range = data.series ? 'Runs ' + data.start + '–' + (data.start + data.series.length - 1) + ' · ' : '';
    fileStatus.textContent = range + data.cpu + ' · ' + data.date.slice(0, 10) + ' UTC';
    if (matched(data)) {
      fileStatus.textContent += (data.profile === 'monitored'
        ? ' · Monitored · Host allowlist, security headers, request IDs and metrics'
        : ' · Basic · JSON, nosniff and request IDs');
    }
    if (!local && sample === 'current') {
      fileStatus.textContent = data.series.length === 1
        ? 'Apple M2 · Run ' + data.start + ' of 6 for every server · Selected by the highest shanraq net/http median on warm GET /items/42 with 8 workers.'
        : 'Apple M2 · Six runs of seven rounds · 17 December 2026';
    }
    const repo = 'https://github.com/DauletBai/shanraq.com';
    meta.append(el('span', data.go + ' · ' + data.platform),
      el('span', data.cpu + ' · ' + data.cpus + ' logical CPUs'), el('span', 'GOMAXPROCS=' + data.procs));
    const revisions = new Map();
    for (const [i, r] of (data.series || [data]).entries()) {
      if (!revisions.has(r.revision)) revisions.set(r.revision, []);
      revisions.get(r.revision).push((data.start || 1) + i);
    }
    for (const [revision, runs] of revisions) {
      const source = el('a', (data.series ? (runs.length === 1 ? 'Run ' : 'Runs ') + runs.join(', ') + ' · ' : 'Shanraq ') + revision.slice(0, 8) + ' ↗');
      source.href = repo + '/tree/' + revision;
      meta.append(source);
    }
    if (!local && sample === 'ci') {
      const job = el('a', 'GitHub Actions ↗');
      job.href = repo + '/actions/runs/' + data.run;
      meta.append(job);
    }
    workload.value = params.get('route') === '/items' ? '/items' : '/items/42';
    selectMode();
    draw(false);
    controls.hidden = false;
    controls.onchange = draw;
    for (const button of modes) {
      button.onclick = () => {
        if (mode === button.value) return;
        mode = button.value;
        selectMode();
        draw();
      };
    }
  }

  status.textContent = 'Loading benchmark results…';
  fetch(reportURL, {cache: 'no-cache'}).then(response => {
    if (!response.ok) throw Error();
    return response.json();
  }).then(data => {
    published = prepare(data, sample === 'latest');
    if (matchedSamples.includes(sample) && (!matched(published) || published.profile !== sample)) throw Error();
    if (sample === 'current' || matched(published)) setupSeries(published);
    else show(published);
    document.querySelector('#local-label').hidden = false;
    restore.onclick = () => {
      show(published);
      history.replaceState(null, '', '?' + params + location.hash);
    };
    input.onchange = async () => {
      const file = input.files[0];
      if (!file) return;
      input.value = '';
      try {
        if (file.size > 1048576) throw Error();
        show(prepare(JSON.parse(await file.text())));
        fileStatus.textContent = 'Viewing local report · ' + file.name;
      } catch {
        fileStatus.textContent = 'Invalid report. Choose matched-basic.json, matched-monitored.json, independent.json or fiber.json (up to 1 MB). The chart is unchanged.';
      }
    };
  }).catch(() => {
    status.textContent = 'Unable to display the results. Reload the page or download the raw JSON.';
  });
})();
