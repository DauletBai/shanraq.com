const get = id => document.getElementById(id);
const request = path => fetch(path,{cache:'no-store'});
const fail = () => get('message').textContent = 'Unable to reach the demo server.';
async function refresh() {
  const data = await (await request('/snapshot')).json();
  get('requests').textContent = data.Requests;
  get('active').textContent = data.InFlight;
  get('errors').textContent = data.Status[5];
  get('mean').textContent = data.Requests ? (1000*data.DurationSeconds/data.Requests).toFixed(2)+' ms' : '—';
}
const historyBody = document.querySelector('tbody');
for (const button of document.querySelectorAll('[data-path]')) button.onclick = async () => {
  const start = performance.now();
  const path = '/api/'+button.dataset.path;
  get('message').textContent = 'Sending…';
  const timer = setTimeout(() => refresh().catch(fail),180);
  try {
    const result = await request(path);
    await result.text();
    const row = historyBody.insertRow(0);
    const id = result.headers.get('X-Request-ID');
    for (const text of [path,result.status,Math.round(performance.now()-start)+' ms',id]) row.insertCell().textContent = text;
    if (!result.ok) row.cells[1].className = 'error';
    if (historyBody.rows.length>6) historyBody.deleteRow(-1);
    get('message').textContent = path+' returned HTTP '+result.status+'.';
    await refresh();
  } catch { fail(); } finally { clearTimeout(timer); }
};
let online;
async function probes(){
  const [live,ready] = await Promise.all([request('/healthz'),request('/readyz')]);
  for (const [id,response] of [['live',live],['ready',ready]]) {
    get(id).textContent = 'HTTP '+response.status;
    get(id).classList.toggle('error',!response.ok);
  }
  online = ready.ok;
  get('toggle').textContent = online ? 'Pause dependency' : 'Resume dependency';
  get('toggle').disabled = false;
}
get('toggle').onclick = async () => {
  get('toggle').disabled = true;
  try {
    const r = await fetch('/dependency/'+(online?'offline':'online'),{method:'POST',headers:{'X-Shanraq-Request':'1'}});
    if (!r.ok) throw Error();
    await probes();
  } catch { get('toggle').disabled = false; fail(); }
};
Promise.all([refresh(),probes()]).catch(fail);
