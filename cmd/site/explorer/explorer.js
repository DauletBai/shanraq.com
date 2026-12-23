'use strict';
const $ = selector => document.querySelector(selector);
const make = (tag, text) => {
  const el = document.createElement(tag);
  if (text !== undefined) el.textContent = text;
  return el;
};
const operations = [];
const inputs = new Map();
let spec, current, pending;
const schema = s => s.$ref ? spec.components.schemas[s.$ref.split('/').pop()] : s;
const media = section => schema(Object.values(section.content)[0].schema);
const method = name => {
  const tag = make('b', name);
  tag.dataset.method = name;
  return tag;
};

function selectOperation() {
  pending?.abort();
  pending = null;
  const id = location.hash.slice(1);
  current = operations.find(entry => entry.op.operationId === id) || operations[0];
  const {op, verb} = current;
  for (const entry of operations) {
    if (entry === current) entry.link.setAttribute('aria-current', 'page');
    else entry.link.removeAttribute('aria-current');
  }
  $('h1').textContent = op.summary;
  $('#method').textContent = $('#method').dataset.method = verb;
  $('#fields').replaceChildren();
  inputs.clear();
  for (const p of op.parameters || []) {
    const label = make('label', p.name);
    const choices = p.schema.enum || (p.schema.type === 'boolean' ? ['true', 'false'] : null);
    const field = make(choices ? 'select' : 'input');
    if (choices) {
      if (!p.required && !p.schema.default) field.add(new Option('Any', ''));
      for (const value of choices) field.add(new Option(value, value));
    }
    field.required = Boolean(p.required);
    field.name = p.name;
    field.value = p.in === 'path' ? '1' : (p.schema.default ?? '');
    if (p.schema.type === 'integer') field.inputMode = 'numeric';
    if (p.name === 'after') field.placeholder = 'First page';
    label.append(make('small', p.schema.format || p.schema.type), field);
    inputs.set(p.name, field);
    $('#fields').append(label);
  }
  $('#params').hidden = $('#fields').hidden = !inputs.size;
  $('#payload').hidden = !op.requestBody;
  $('textarea').disabled = !op.requestBody;
  if (op.requestBody) {
    const sample = {};
    for (const [key, field] of Object.entries(media(op.requestBody).properties)) {
      sample[key] = {string:'Sample', integer:1, boolean:true}[field.type];
    }
    $('textarea').value = JSON.stringify(sample, null, 2);
  }
  $('#schema').replaceChildren();
  for (const [status, response] of Object.entries(op.responses)) {
    const entry = make('p', status + ' · ' + response.description);
    if (response.content) {
      entry.append(make('code', '  ' + Object.keys(response.content)[0]));
      if (status.startsWith('2')) {
        const model = media(response);
        const row = model.type === 'array' ? schema(model.items) : model;
        const fields = Object.entries(row.properties).map(([key, val]) => key + ': ' + (val.format || val.type));
        entry.append(make('pre', fields.join('\n')));
      }
    }
    $('#schema').append(entry);
  }
  $('#result').textContent = '';
  $('#next').hidden = true;
  $('#output').textContent = 'Send a request to view the response.';
  $('form button').disabled = false;
  updatePath();
}

function updatePath() {
  let url = current.path;
  const query = new URLSearchParams();
  for (const [key, field] of inputs) {
    if (key === 'id') url = url.replace('{id}', encodeURIComponent(field.value));
    else if (field.value !== '') query.set(key, field.value);
  }
  if (query.size) url += '?' + query;
  $('#path').textContent = url;
  return url;
}

function show(data) {
  const output = $('#output');
  output.replaceChildren();
  const pretty = JSON.stringify(data, null, 2);
  for (const part of pretty.split(/("(?:[^"\\]|\\.)*":?|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|true|false|null)/g)) {
    if (!part) continue;
    const node = make('span', part);
    if (part.startsWith('"')) node.className = part.endsWith(':') ? 'key' : 'string';
    else if (/^[-0-9]/.test(part)) node.className = 'number';
    else if (/^[tfn]/.test(part)) node.className = 'literal';
    output.append(node);
  }
}

$('form').oninput = event => {
  $('#next').hidden = true;
  if (inputs.has('after') && event.target.name !== 'after') inputs.get('after').value = '';
  updatePath();
};
$('form').onsubmit = async event => {
  event.preventDefault();
  const url = updatePath();
  if (!url.startsWith('/api/') || !/^\d+$/.test(inputs.get('id')?.value ?? '1')) {
    $('#output').textContent = 'Enter a numeric record ID.';
    return;
  }
  if (['DELETE','PUT'].includes(current.verb) && !confirm(current.verb + ' ' + url + '?')) return;
  const controller = new AbortController();
  pending?.abort();
  pending = controller;
  const options = {method:current.verb, signal:controller.signal, mode:'same-origin', redirect:'error'};
  if (current.op.requestBody) {
    options.headers = {'Content-Type':'application/json'};
    options.body = $('textarea').value;
  }
  $('form button').disabled = true;
  $('#next').hidden = true;
  $('#result').className = '';
  $('#result').textContent = 'Sending…';
  const start = performance.now();
  try {
    const response = await fetch(url, options);
    const text = await response.text();
    if (pending !== controller) return;
    $('#result').textContent = response.status + ' · ' + Math.round(performance.now() - start) + ' ms';
    $('#result').className = response.ok ? 'ok' : 'failed';
    $('#output').textContent = text || 'No content';
    if (!text) return;
    const data = JSON.parse(text, (key, value, ctx) => {
      if (typeof value === 'number' && !Number.isSafeInteger(value) && ctx?.source && JSON.rawJSON) return JSON.rawJSON(ctx.source);
      return value;
    });
    show(data);
    const next = response.headers.get('X-Next-After');
    if (inputs.has('after') && next) {
      $('#next').hidden = false;
      $('#next').onclick = () => {
        inputs.get('after').value = next;
        $('form').requestSubmit();
      };
    }
  } catch (error) {
    if (pending === controller && !(error instanceof SyntaxError)) {
      $('#result').textContent = 'Request failed';
      $('#output').textContent = error.message;
    }
  } finally {
    if (pending === controller) $('form button').disabled = false;
  }
};

async function load() {
  const response = await fetch('/openapi.json');
  if (!response.ok) throw Error('Unable to load OpenAPI JSON.');
  spec = await response.json();
  $('#version').textContent = spec.info.version;
  let group;
  for (const [path, item] of Object.entries(spec.paths)) {
    for (const verb of ['GET','POST','PUT','DELETE']) {
      const op = item[verb.toLowerCase()];
      if (!op) continue;
      if (group !== op.tags[0]) {
        group = op.tags[0];
        $('nav').append(make('h3', group));
      }
      const link = make('a');
      link.href = '#' + op.operationId;
      link.append(method(verb), make('span', op.summary));
      $('nav').append(link);
      operations.push({op, path, verb, link});
    }
  }
  if (!operations.length) {
    $('#message').textContent = 'No resources yet. Run shnrq resource products name:string and restart the application.';
    return;
  }
  $('#message').hidden = true;
  $('#operation').hidden = false;
  $('#search').oninput = () => {
    const term = $('#search').value.trim().toLowerCase();
    for (const {link, path} of operations) link.hidden = !(link.textContent + path).toLowerCase().includes(term);
    for (const h of document.querySelectorAll('nav h3')) h.hidden = !operations.some(e => !e.link.hidden && e.op.tags[0] === h.textContent);
  };
  window.addEventListener('hashchange', selectOperation);
  selectOperation();
}
load().catch(error => { $('#message').hidden = false; $('#message').textContent = error.message; });
