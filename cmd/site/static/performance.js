(() => {
  const get = id => document.getElementById('perf-' + id);
  const set = get('set'), metric = get('metric'), file = get('file');
  const note = get('note'), bars = get('bars'), source = get('source');
  let report, version = 0;
  function render() {
    if (!report) return;
    const unit = metric.value;
    const rate = unit === 'rps';
    const {workers, runs, requests} = report.settings;
    const values = Object.entries(report.samples).map(([name, samples]) => {
      const numbers = samples.map(s => s[unit]).sort((a, b) => a - b);
      const mid = Math.floor(numbers.length / 2);
      return {name, value: (numbers[mid] + numbers[numbers.length - 1 - mid]) / 2};
    }).sort((a, b) => rate ? b.value - a.value : a.value - b.value);
    const max = Math.max(...values.map(row => row.value));
    const onlyJSON = values.every(row => row.name.endsWith('/json'));
    note.textContent = workers + ' workers · ' + runs + ' runs × ' + requests.toLocaleString('en') +
      ' requests · ' + (rate ? 'Higher is better' : 'Lower is better');
    bars.replaceChildren();
    for (const {name, value} of values) {
      const row = document.createElement('div');
      row.className = 'perf-row' + (name.startsWith('Shanraq/') ? ' primary' : '');
      const bar = document.createElement('i');
      bar.style.width = (100 * value / max) + '%';
      const number = document.createElement('span');
      number.textContent = value.toLocaleString('en', {maximumFractionDigits:rate ? 0 : 1}) + (rate ? '' : ' µs');
      row.append(onlyJSON ? name.slice(0, -5) : name, bar, number);
      bars.append(row);
    }
  }
  async function load(local) {
    const current = ++version;
    report = null;
    bars.replaceChildren();
    source.hidden = true;
    note.textContent = 'Loading samples…';
    try {
      const url = '/static/perf-' + set.value + '.json';
      if (local && local.size > 1048576) throw Error();
      const data = local ? JSON.parse(await local.text()) : await (await fetch(url)).json();
      if (current !== version) return;
      const {workers, runs, requests} = data.settings;
      const groups = Object.values(data.samples);
      if (![workers, runs, requests].every(n => Number.isSafeInteger(n) && n > 0) ||
          !groups.length || groups.length > 100 ||
          groups.some(samples => !Array.isArray(samples) || samples.length !== runs ||
            samples.some(s => !['rps','p50_us','p95_us','p99_us'].every(k => Number.isFinite(s[k]) && s[k] > 0)))) throw Error();
      if (local) {
        let option = set.querySelector('[value="local"]');
        if (!option) set.add(option = new Option('', 'local'));
        option.textContent = local.name;
        set.value = 'local';
      } else {
        source.href = url;
        source.hidden = false;
      }
      report = data;
      render();
    } catch {
      if (current === version) note.textContent = 'Could not read this report. Choose a Shanraq JSON report under 1 MB.';
    }
  }
  set.onchange = () => load(set.value === 'local' ? file.files[0] : null);
  metric.onchange = render;
  file.onchange = () => { if (file.files[0]) load(file.files[0]); };
  load();
})();
