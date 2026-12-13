const scope = () => document.querySelector('input:checked').value;
const client = document.querySelector('select');
const buttons = document.querySelectorAll('[data-count]');
const bars = document.querySelector('#bars');
const historyBody = document.querySelector('tbody');
const statusLine = document.querySelector('#status');
const retry = document.querySelector('#retry');
const names = {user:'User',key:'API key',ip:'IP'};
const hints = {
  user:'Sam’s two keys share one quota. Aida has her own.',
  key:'Each key has its own quota, even when the user stays the same.',
  ip:'All three clients use the same IP address and share one quota.'
};
for (const input of document.querySelectorAll('input')) input.onchange = () => {
  document.querySelector('#hint').textContent = hints[scope()];
};
for (let i=0;i<8;i++) bars.append(document.createElement('span'));
let timer;
for (const button of buttons) button.onclick = async () => {
  const count = Number(button.dataset.count);
  const mode = scope();
  const label = client.selectedOptions[0].textContent;
  const headers = {Authorization:'Bearer '+client.value};
  buttons.forEach(b => b.disabled = true);
  clearInterval(timer);
  retry.textContent = '';
  statusLine.textContent = 'Sending…';
  try {
    const results = await Promise.all(Array.from({length:count}, () => fetch('/api/'+mode,{headers})));
    if (results.some(r => r.status !== 204 && r.status !== 429)) throw new Error('Unexpected response. Reload the page to refresh demo keys.');
    const allowed = results.filter(r => r.ok).length;
    Array.from(bars.children).forEach((bar,i) => bar.className = i >= count ? '' : results[i].ok ? 'accepted' : 'rejected');
    statusLine.textContent = allowed+' allowed · '+(count-allowed)+' limited';
    const row = historyBody.insertRow(0);
    for (const text of [label,names[mode],allowed,count-allowed]) row.insertCell().textContent = text;
    if (historyBody.rows.length > 5) historyBody.deleteRow(-1);
    const seconds = Math.max(...results.map(r => Number(r.headers.get('Retry-After'))));
    if (seconds) {
      const end = Date.now()+seconds*1000;
      const update = () => {
        const left = Math.ceil((end-Date.now())/1000);
        retry.textContent = left>0 ? 'Retry in '+left+' s' : 'Ready to retry.';
        if (left<=0) clearInterval(timer);
      };
      timer = setInterval(update,250);
      update();
    } else retry.textContent = 'All requests returned HTTP 204.';
  } catch (error) {
    statusLine.textContent = error.message;
  } finally {
    buttons.forEach(b => b.disabled = false);
  }
};
