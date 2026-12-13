const buttons = document.querySelectorAll('[data-count]');
const statusLine = document.querySelector('#status');
const historyBody = document.querySelector('tbody');
async function load() {
  const start = performance.now();
  const response = await fetch('/api/report', {credentials:'omit'});
  if (!response.ok) throw new Error('Could not load the report.');
  const data = await response.json();
  return {data, cache:response.headers.get('X-Cache') || 'BYPASS', elapsed:Math.round(performance.now()-start)};
}
for (const button of buttons) button.onclick = async () => {
  buttons.forEach(b => b.disabled = true);
  const count = Number(button.dataset.count);
  statusLine.textContent = count ? 'Loading…' : 'Clearing…';
  try {
    if (!count) {
      const response = await fetch('/invalidate', {method:'POST',headers:{'X-Shanraq-Request':'1'}});
      if (!response.ok) throw new Error('Could not clear the tag.');
      statusLine.textContent = 'Tag cleared. The next request will run the query again.';
      return;
    }
    const results = await Promise.all(Array.from({length:count},load));
    for (const {data,cache,elapsed} of results) {
      document.querySelector('#cups').textContent = data.Cups;
      document.querySelector('#query').textContent = data.Query;
      document.querySelector('#render').textContent = data.Render;
      const row = historyBody.insertRow(0);
      for (const text of [cache,data.Query,data.Render,elapsed+' ms']) row.insertCell().textContent = text;
      if (historyBody.rows.length > 10) historyBody.deleteRow(-1);
    }
    const hits = results.filter(r => r.cache === 'HIT').length;
    statusLine.textContent = hits + ' of ' + count + ' served from the HTTP cache.';
  } catch (error) {
    statusLine.textContent = error.message;
  } finally {
    buttons.forEach(b => b.disabled = false);
  }
};
