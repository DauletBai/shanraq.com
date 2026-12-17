(() => {
  const controls = document.querySelector('#bench-controls');
  const workload = document.querySelector('#workload');
  const workers = document.querySelector('#workers');
  const metric = document.querySelector('#metric');
  const loopback = document.querySelector('#bench-loopback');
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
  const samples = ['current', 'dec16', 'peak', 'latest', 'ci', 'm2-first', 'm2'];
  const sample = samples.find(id => id === params.get('sample')) || 'current';
  const reportURL = sample === 'ci' ? '/static/benchmarks.json'
    : '/static/benchmarks-' + (sample === 'latest' ? 'peak' : sample) + '.json';
  const download = document.querySelector('#bench-download');
  download.href = reportURL;
  if (sample === 'latest') download.lastChild.textContent = 'Download all six runs';
  document.querySelector('#bench-' + sample).setAttribute('aria-current', 'page');
  if (['peak', 'latest', 'm2-first', 'm2'].includes(sample)) document.querySelector('.bench-archive').open = true;
  let mode = params.get('mode') === 'cold' ? 'cold' : 'warm';
  const restore = document.querySelector('#restore-report');
  const fileStatus = document.querySelector('#bench-file-status');
  const input = document.querySelector('#local-report');
  let report, published;

  function el(tag, text, className) {
    const node = document.createElement(tag);
    if (text !== undefined) node.textContent = text;
    if (className) node.className = className;
    return node;
  }

  function selectMode() {
    for (const button of modes) button.setAttribute('aria-pressed', button.value === mode);
    workers.disabled = mode === 'cold';
    workers.value = mode === 'cold' ? '1' : (params.get('workers') === '1' ? '1' : '8');
    metric.replaceChildren(...Object.entries(metrics[mode]).map(([key, [title]]) => new Option(title, key)));
    if (Object.hasOwn(metrics[mode], params.get('metric'))) metric.value = params.get('metric');
  }

  function draw(updateURL = true) {
    const key = metric.value;
    const [title, unit, explanation] = metrics[mode][key];
    const cold = mode === 'cold';
    const higher = key === 'rps';
    const count = report.cold[0].first_us.length;
    const format = new Intl.NumberFormat('en-US', {maximumFractionDigits: higher ? 0 : 2}).format;
    const rows = (cold ? report.cold : report.groups)
      .filter(g => g.route === workload.value && (cold || g.workers === Number(workers.value)))
      .filter(g => g.server !== (loopback.checked ? 'Shanraq' : 'Shanraq-Read'))
      .map(g => {
        const values = (cold ? g[key] : g.runs.map(r => r[key])).map(x => key === 'launch_us' ? x / 1000 : x);
        const sorted = [...values].sort((a, b) => a - b);
        const mid = Math.floor(sorted.length / 2);
        const median = (sorted[mid] + sorted[sorted.length - 1 - mid]) / 2;
        const high = sorted.at(-1);
        return {server: g.server, values, median, low: sorted[0], high, score: median};
      });
    rows.sort((a, b) => higher ? b.score - a.score : a.score - b.score);
    const max = Math.max(...rows.map(row => row.score));
    const heading = el('div', undefined, 'bench-grid bench-heading');
    heading.append(el('span', 'Server'), el('span', title), el('span', 'Median · ' + unit),
      el('span', 'Min – max'));
    chart.replaceChildren(heading);
    for (const {server, score, median, low, high, values} of rows) {
      const [base, version] = server.split('-v');
      const name = {'net-http': 'net/http', 'Goravel-Gin': 'Goravel · Gin', 'Laravel-Go': 'Laravel Go', 'Shanraq-Read': 'Shanraq'}[base] || base;
      const label = el('span', name, 'bench-name');
      const backend = loopback.checked ? 'Loopback only' : 'net/http';
      label.append(el('small', name === 'Shanraq' ? backend + ' · ' + revisionLabel(report) : version ? 'v' + version : report.go));
      const details = el('details');
      const summary = el('summary', undefined, 'bench-grid');
      const bar = el('progress');
      bar.setAttribute('aria-hidden', 'true');
      bar.max = max;
      bar.value = score;
      const range = el('span', format(low) + ' – ' + format(high), 'bench-range');
      range.prepend(el('span', 'Min – max · ', 'bench-mobile'));
      summary.append(label, bar, el('strong', format(score)), range);
      const runs = el('ol');
      values.forEach((v, i) => {
        const li = el('li');
        const run = report.series ? 'Run ' + (report.start + Math.floor(i / 7)) + ' · ' : '';
        const edge = low === high ? '' : v === low ? ' · min' : v === high ? ' · max' : '';
        li.append(el('small', run + 'Round ' + (i % 7 + 1)), el(edge ? 'strong' : 'span', format(v) + ' ' + unit + edge));
        runs.append(li);
      });
      details.append(summary, runs);
      chart.append(details);
    }
    status.textContent = (higher ? 'Higher' : 'Lower') + ' is better · ' + explanation +
      ' Ranked by median. Expand a row to inspect every round.';
    note.textContent = count + (cold ? ' fresh processes per server and route · 1 first request per process' :
      ' rounds per server · 500 warmup requests + 10,000 timed requests per round');
    params.set('mode', mode);
    params.set('route', workload.value);
    if (!cold) params.set('workers', workers.value);
    params.set('metric', key);
    if (loopback.checked) params.set('backend', 'read');
    else params.delete('backend');
    const settings = new URLSearchParams(params);
    for (const id of samples) {
      if (id === 'current') settings.delete('sample');
      else settings.set('sample', id);
      document.querySelector('#bench-' + id).href = '/benchmarks?' + settings;
    }
    if (updateURL && report === published) history.replaceState(null, '', '?' + params + location.hash);
  }

  // Only display reports from the same protocol and version matrix.
  function validate(data) {
    const valid = n => Number.isFinite(n) && n > 0;
    if (Object.hasOwn(data, 'series') || data.framework !== data.revision || data.requests !== 10000 || data.warmup !== 500 || data.procs !== 2 ||
        !Number.isInteger(data.cpus) || !valid(data.cpus) || !Number.isFinite(Date.parse(data.date)) || !/^[0-9a-f]{40}$/.test(data.revision) || typeof data.run !== 'string' ||
        ![data.date, data.cpu, data.go, data.platform].every(v => typeof v === 'string' && v.length <= 150)) throw Error();
    const servers = data.cold.length === 6
      ? ['Shanraq', 'Fiber-v3.7.0', 'Shanraq-Read']
      : ['Shanraq', 'net-http', 'Chi-v5.5.0', 'Gin-v1.12.0', 'Echo-v5.5.0', 'Fiber-v3.7.0', 'Goravel-Gin-v1.18.1'];
    if (data.cold.length >= 16) servers.push('Laravel-Go-v0.3.0');
    if (data.cold.length === 18) servers.push('Shanraq-Read');
    for (const section of ['cold', 'groups']) {
      const cold = section === 'cold';
      const groups = data[section];
      if (!Array.isArray(groups) || groups.length !== servers.length * (cold ? 2 : 4)) throw Error();
      const seen = new Set();
      for (const g of groups) {
        const key = JSON.stringify([g.server, g.route, g.workers]);
        if (seen.has(key) || !servers.includes(g.server) || !['/items/42', '/items'].includes(g.route) ||
            (cold ? g.workers !== undefined : ![1, 8].includes(g.workers))) throw Error();
        seen.add(key);
        if (cold) {
          for (const k of Object.keys(metrics.cold)) {
            if (!Array.isArray(g[k]) || g[k].length !== 7 || !g[k].every(valid)) throw Error();
          }
          if (g.first_us.some((v, i) => v > g.launch_us[i])) throw Error();
        } else if (!Array.isArray(g.runs) || g.runs.length !== 7 || g.runs.some(r =>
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
      if (r.run || r.cold.length !== 18 || ['go', 'cpu', 'cpus', 'platform'].some(k => r[k] !== first[k]) ||
          (i && Date.parse(r.date) <= Date.parse(raw[i - 1].date))) throw Error();
    });
    const series = latest ? raw.slice(-4) : raw;
    const data = {...series[0], series, start: raw.length - series.length + 1};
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

  function revisionLabel(data) {
    return new Set((data.series || [data]).map(r => r.revision)).size > 1 ? '2 revisions' : data.revision.slice(0, 8);
  }

  const command = document.querySelector('#bench-command');
  function reproduce(data) {
    const lines = ['git clone https://github.com/DauletBai/shanraq.com', 'cd shanraq.com'];
    let previous;
    for (const [i, r] of (data.series || [data]).entries()) {
      if (r.revision !== previous) lines.push('git checkout ' + r.revision);
      lines.push(r.cold.length === 6 ? 'make perf-fiber' : 'make perf-independent');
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
    command.textContent = reproduce(data);
    const hasLoopback = data.cold.some(g => g.server === 'Shanraq-Read');
    document.querySelector('#bench-read').hidden = !hasLoopback;
    loopback.parentElement.hidden = !hasLoopback;
    loopback.checked = hasLoopback && params.get('backend') === 'read';
    document.querySelector('#bench-others').hidden = data.cold.length === 6;
    document.querySelector('#bench-history').hidden = local;
    document.querySelector('#bench-source').textContent = data.cold.length / 2 + ' server configurations · ' +
      data.cold[0].first_us.length + ' rounds per scenario';
    const range = data.series ? 'Runs ' + data.start + '–' + (data.start + data.series.length - 1) + ' · ' : '';
    fileStatus.textContent = range + data.cpu + ' · ' + data.date.slice(0, 10) + ' UTC';
    const repo = 'https://github.com/DauletBai/shanraq.com';
    meta.append(el('span', data.go + ' · ' + data.platform),
      el('span', data.cpu + ' · ' + data.cpus + ' logical CPUs'), el('span', 'GOMAXPROCS=' + data.procs));
    const revisions = new Map();
    for (const [i, r] of (data.series || [data]).entries()) {
      if (!revisions.has(r.revision)) revisions.set(r.revision, []);
      revisions.get(r.revision).push((data.start || 1) + i);
    }
    for (const [revision, runs] of revisions) {
      const source = el('a', (data.series ? 'Runs ' + runs.join(', ') + ' · ' : 'Shanraq ') + revision.slice(0, 8) + ' ↗');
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
    show(published);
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
        fileStatus.textContent = 'Invalid report. Choose independent.json or fiber.json from this benchmark version (up to 1 MB). The chart is unchanged.';
      }
    };
  }).catch(() => {
    status.textContent = 'Unable to display the results. Reload the page or download the raw JSON.';
  });
})();
