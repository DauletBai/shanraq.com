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
  const samples = ['m2-first', 'm2'];
  const sample = samples.find(id => id === params.get('sample'));
  const reportURL = sample ? '/static/benchmarks-' + sample + '.json' : '/static/benchmarks.json';
  const download = document.querySelector('#bench-download');
  download.href = reportURL;
  document.querySelector('#bench-' + (sample || 'ci')).setAttribute('aria-current', 'page');
  const description = sample ? 'Two independent runs on 15 Dec 2026 with Go 1.27.5. Expand each row to check the spread across rounds.' : '';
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
    const format = new Intl.NumberFormat('en-US', {maximumFractionDigits: higher ? 0 : 2}).format;
    const rows = (cold ? report.cold : report.groups)
      .filter(g => g.route === workload.value && (cold || g.workers === Number(workers.value)))
      .map(g => {
        const values = (cold ? g[key] : g.runs.map(r => r[key])).map(x => key === 'launch_us' ? x / 1000 : x);
        const sorted = [...values].sort((a, b) => a - b);
        return {server: g.server, values, median: sorted[3], low: sorted[0], high: sorted[6]};
      });
    rows.sort((a, b) => higher ? b.median - a.median : a.median - b.median);
    const max = Math.max(...rows.map(row => row.median));
    const heading = el('div', undefined, 'bench-grid bench-heading');
    heading.append(el('span', 'Server'), el('span', title), el('span', 'Median · ' + unit), el('span', 'Min – max'));
    chart.replaceChildren(heading);
    for (const {server, median, low, high, values} of rows) {
      const [base, version] = server.split('-v');
      const name = {'net-http': 'net/http', 'Goravel-Gin': 'Goravel · Gin', 'Laravel-Go': 'Laravel Go', 'Shanraq-Read': 'Shanraq · Read'}[base] || base;
      const label = el('span', name, 'bench-name');
      label.append(el('small', version ? 'v' + version : base.startsWith('Shanraq') ? report.framework.slice(0, 8) : report.go));
      const details = el('details');
      const summary = el('summary', undefined, 'bench-grid');
      const bar = el('progress');
      bar.setAttribute('aria-hidden', 'true');
      bar.max = max;
      bar.value = median;
      summary.append(label, bar, el('strong', format(median)), el('span', format(low) + ' – ' + format(high), 'bench-range'));
      const runs = el('ol');
      values.forEach((v, i) => {
        const li = el('li');
        li.append(el('small', 'Round ' + (i + 1)), el('span', format(v) + ' ' + unit));
        runs.append(li);
      });
      details.append(summary, runs);
      chart.append(details);
    }
    status.textContent = (higher ? 'Higher' : 'Lower') + ' is better · ' + explanation;
    note.textContent = cold ? '7 fresh processes per server and route · 1 first request per process' :
      '7 rounds per server · 500 warmup requests + 10,000 timed requests per round';
    params.set('mode', mode);
    params.set('route', workload.value);
    if (!cold) params.set('workers', workers.value);
    params.set('metric', key);
    const settings = new URLSearchParams(params);
    settings.delete('sample');
    document.querySelector('#bench-ci').href = '/benchmarks?' + settings;
    for (const id of samples) {
      settings.set('sample', id);
      document.querySelector('#bench-' + id).href = '/benchmarks?' + settings;
    }
    if (updateURL && report === published) history.replaceState(null, '', '?' + params + location.hash);
  }

  // Only display reports from the same protocol and version matrix.
  function validate(data) {
    const valid = n => Number.isFinite(n) && n > 0;
    if (data.framework !== data.revision || data.requests !== 10000 || data.warmup !== 500 || data.procs !== 2 ||
        !Number.isInteger(data.cpus) || !valid(data.cpus) || !Number.isFinite(Date.parse(data.date)) || !/^[0-9a-f]{40}$/.test(data.revision) || typeof data.run !== 'string' ||
        ![data.date, data.cpu, data.go, data.platform].every(v => typeof v === 'string' && v.length <= 150)) throw Error();
    const servers = ['Shanraq', 'net-http', 'Chi-v5.5.0', 'Gin-v1.12.0', 'Echo-v5.5.0', 'Fiber-v3.7.0', 'Goravel-Gin-v1.18.1'];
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

  const command = document.querySelector('#bench-command');
  const originalCommand = command.textContent;
  function show(data) {
    validate(data);
    const local = data !== published;
    restore.hidden = !local;
    download.hidden = local;
    meta.replaceChildren();
    report = data;
    command.textContent = sample || local
      ? 'git checkout ' + data.revision + '\nmake perf-independent'
      : originalCommand;
    document.querySelector('#bench-read').hidden = data.cold.length !== 18;
    document.querySelector('#bench-source').textContent = 'Shanraq ' + data.framework.slice(0, 8) + ' · ' + data.cold.length / 2 + ' Go servers';
    const repo = 'https://github.com/DauletBai/shanraq.com';
    const source = el('a', 'Shanraq ' + data.framework.slice(0, 8) + ' ↗');
    source.href = repo + '/tree/' + data.revision;
    const job = el('a', 'GitHub Actions ↗');
    job.href = repo + '/actions/runs/' + data.run;
    meta.append(el('span', data.date.slice(0, 10) + ' UTC'), el('span', data.go + ' · ' + data.platform),
      el('span', data.cpu + ' · ' + data.cpus + ' logical CPUs'), el('span', 'GOMAXPROCS=' + data.procs));
    if (!local && !sample) meta.append(source, job);
    else meta.append(el('span', 'Revision ' + data.revision.slice(0, 12)));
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
    published = data;
    fileStatus.textContent = description;
    show(data);
    document.querySelector('#local-label').hidden = false;
    restore.onclick = () => {
      fileStatus.textContent = description;
      show(published);
      history.replaceState(null, '', '?' + params + location.hash);
    };
    input.onchange = async () => {
      const file = input.files[0];
      if (!file) return;
      input.value = '';
      try {
        if (file.size > 1048576) throw Error();
        show(JSON.parse(await file.text()));
        fileStatus.textContent = 'Viewing local report · ' + file.name;
      } catch {
        fileStatus.textContent = 'Invalid report. Choose independent.json from this benchmark version (up to 1 MB). The chart is unchanged.';
      }
    };
  }).catch(() => {
    status.textContent = 'Unable to display the results. Reload the page or download the raw JSON.';
  });
})();
