import {connect} from '/live/client.js';

const $ = id => document.getElementById(id);
const feed = $('feed');
let client, cursor = '', empty = true;
function line(...values) {
  const li = document.createElement('li');
  for (const text of values) {
    const item = document.createElement('span');
    item.textContent = text;
    li.append(item);
  }
  if (empty) feed.replaceChildren();
  empty = false;
  feed.prepend(li);
  if (feed.children.length > 40) feed.lastElementChild.remove();
}
function start() {
  client?.close();
  const transport = $('transport').value;
  client = connect('/live/' + $('city').value + '/' + transport, {
    transport, after: cursor,
    onState(state) {
      $('state').textContent = state === 'closed' ? 'Disconnected' : state[0].toUpperCase() + state.slice(1);
      $('state').dataset.state = state;
      $('publish').disabled = state !== 'connected';
      $('connection').textContent = state === 'closed' ? 'Connect' : 'Disconnect';
    },
    onEvent(event) {
      cursor = event.id;
      if (event.type === 'reset') {
        empty = true;
        line('History expired. Listening for new orders.');
      }
      if (event.type === 'message') line('#' + event.id.split('.').pop(), event.data.tea, event.data.stage);
    }
  });
}
$('city').onchange = () => {
  cursor = '';
  empty = true;
  feed.replaceChildren();
  line('Waiting for the first order update…');
  empty = true;
  start();
};
$('transport').onchange = start;
$('connection').onclick = () => $('state').dataset.state === 'closed' ? start() : client.close();
$('publish').onclick = async () => {
  const data = {tea: $('drink').value, stage: $('stage').value};
  try {
    if ($('transport').value === 'ws') client.send(data);
    else {
      const response = await fetch('/live/' + $('city').value, {
        method: 'POST', headers: {'Content-Type':'application/json'}, body: JSON.stringify(data)
      });
      if (!response.ok) throw Error();
    }
  } catch {
    line('Update failed. Check your connection and try again.');
  }
};
window.addEventListener('pagehide', () => client.close());
window.addEventListener('pageshow', e => { if (e.persisted) start(); });
start();
