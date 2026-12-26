'use strict';
const el = id => document.getElementById(id);
const persistent = document.body.classList.contains('persistent');
const t = persistent ? translate : text => text;
const label = key => key[0].toUpperCase() + key.slice(1).replaceAll('_',' ');
const hints = {
  int64: 'Whole number', money: 'Whole minor units, e.g. 1250 for 12.50',
  decimal: 'Exact decimal, e.g. 12.50', uuid: 'UUID, e.g. 3f90c931-64ab-4653-8564-91273aadbf13',
  datetime: 'Include your time zone, e.g. 2026-01-01T14:30:00Z', date: 'Calendar date',
  jsonb: 'JSON, e.g. {"active":true}', 'string[]': 'JSON array, e.g. ["tea","coffee"]',
  'int64[]': 'JSON array, e.g. [1,2]', 'bool[]': 'JSON array, e.g. [true,false]'
};
let key, model, selected, version, busy = false, timer;
let cursors = ['0'], nextCursor;
const controls = new Map();
function notice(message, error = false) {
  clearTimeout(timer);
  el('notice').className = error ? 'error' : '';
  el('notice').textContent = message;
  if (message && !error) timer = setTimeout(() => notice(''),3500);
}
async function run(task) {
  if (busy) return;
  busy = true;
  el('workspace').inert=true;
  notice('');
  try { await task(); }
  catch (e) { notice(e instanceof TypeError ? t('Connection lost. Refresh before retrying.') : e.message,true); }
  finally { busy = false; el('workspace').inert=false; }
}
async function request(path, method = 'GET', body, revision) {
  const headers = persistent ? {'X-Shanraq-Request':'1'} : {Authorization: 'Bearer '+key};
  if (persistent && !path.startsWith('/auth/')) Object.assign(headers, modelHeaders());
  if (revision) headers['If-Match']=JSON.stringify(revision);
  if (body) {
    if (new Blob([body]).size > 65536) throw Error(t('Reduce the record size to 64 KiB or less.'));
    headers['Content-Type'] = 'application/json';
  }
  const response = await fetch(path,{headers,method,body,credentials:persistent?'same-origin':'omit',redirect:'error'});
  if (!response.ok) {
    const problem = await response.json().catch(()=>({}));
    if (persistent) throw Object.assign(panelError(response.status,problem,path), {status: response.status});
    if (problem.fields) throw Error(Object.entries(problem.fields).map(([k,v])=>label(k)+' — '+v.replaceAll('_',' ')).join(' · '));
    throw Error(({400:'Check the field types and formats.',401:'Check your preview key in the terminal.',403:'Your role cannot perform this action.',404:'Record no longer available. Refresh the list.',409:'A record conflicts with these values.'})[response.status] || 'Request failed. Refresh and try again.');
  }
  if (response.status !== 204) return response.json();
}
function buildFields() {
  for (const f of model.fields) {
    const options = f.kind==='bool' ? ['true','false'] : f.options;
    const node = document.createElement(options ? 'select' : f.kind.endsWith('[]') || f.kind==='jsonb' || f.kind==='string' ? 'textarea' : 'input');
    node.id = 'field-'+f.name;
    node.required = !f.nullable;
    if (options) {
      node.add(new Option(f.nullable ? t('No value') : t('Choose a value'),''));
      for (const v of options) node.add(new Option(f.name===model.workflow?.field?t(label(v)):v,v));
    }
    if (f.kind==='date') node.type = 'date';
    const title = document.createElement('label');
    title.htmlFor = node.id;
    title.textContent = (f.label || t(label(f.name)))+(f.nullable?' '+t('(optional)'):'');
    el('fields').append(title,node);
    if (persistent && f.target) suggest(node,f.name);
    const hint = f.name===model.workflow?.reference ? 'Use a unique ID. You cannot change it after saving.'
      : f.name===model.workflow?.customerField ? 'Choose an ID from Customers.'
      : f.target ? t('Positive ID from')+' '+f.target : hints[f.kind];
    if (hint) {
      const help = document.createElement('div');
      help.className='hint';
      help.id=node.id+'-hint';
      help.textContent=t(hint);
      node.setAttribute('aria-describedby',help.id);
      el('fields').append(help);
    }
    controls.set(f.name,node);
  }
}
function textField(f) {
  return ['date','datetime','decimal','string','enum','uuid'].includes(f.kind);
}
function value(f,raw) {
  if (raw == null || raw==='null') return '';
  return textField(f) ? JSON.parse(raw) : raw;
}
function body() {
  const entries = model.fields.map(f=>{
    const node = controls.get(f.name);
    let raw = node.value;
    if (!raw && f.nullable) raw='null';
    else if (textField(f)) raw=JSON.stringify(raw);
    else {
      try {
        JSON.parse(raw);
        if (['int64','ref','one','money'].includes(f.kind) && !/^-?(0|[1-9][0-9]*)$/.test(raw)) throw Error();
      } catch {
        node.focus();
        throw Error(t('Check the value')+' · '+(f.label || label(f.name))+'. '+t(hints[f.kind] || 'Enter a positive record ID.'));
      }
    }
    return JSON.stringify(f.name)+':'+raw;
  });
  return '{'+entries.join(',')+'}';
}
function edit(row) {
  selected = row?.id;
  version=row?._version;
  if (persistent) showLinks(row);
  const readOnly = persistent ? !model.permissions.includes('write') : model.role==='viewer';
  el('editor').hidden=readOnly && !row;
  el('heading').textContent = row ? (readOnly?t('Record'):t('Edit'))+' #'+selected : t('New record');
  el('save').textContent = row ? t('Save changes') : t('Create record');
  el('save').hidden=readOnly;
  el('reset').hidden=readOnly || !row;
  el('remove').hidden=!row || (persistent ? !model.permissions.includes('delete') : model.role!=='owner');
  for (const f of model.fields) {
    const node = controls.get(f.name);
    node.value = value(f,row?.[f.name]);
    node.disabled=readOnly;
  }
  if (persistent && model.suite) relatedRecords(row);
  if (persistent && model.workflow) configureWorkflow(row,readOnly);
  for (const button of el('rows').querySelectorAll('button')) button.setAttribute('aria-current',String(button.dataset.id===selected));
}
async function refresh() {
  const rows = await request(persistent ? recordPath(cursors.length-1) : '/records?limit=11&after='+cursors.at(-1));
  if (!rows.length && cursors.length>1) { cursors = persistent ? ['0'] : cursors.slice(0,-1); return refresh(); }
  nextCursor=rows.length>10 ? rows[9].id : null;
  el('pager').hidden = !nextCursor && cursors.length===1;
  el('number').textContent=t('Page')+' '+cursors.length;
  el('next').disabled=!nextCursor;
  el('back').disabled=cursors.length===1;
  el('rows').replaceChildren();
  if (!rows.length) el('rows').textContent=persistent && (query.get('q') || query.get('field')) ? t('No matches. Clear the filters and try again.') : (persistent ? model.permissions.includes('write') : model.role!=='viewer') ? t('No records yet. Use the form to add the first one.') : t('No records yet.');
  for (const row of rows.slice(0,10)) {
    const btn=document.createElement('button'), id=document.createElement('b'), title=document.createElement('span');
    btn.dataset.id=row.id;
    id.textContent='#'+row.id;
    title.textContent=model.fields.slice(0,3).map(f=>value(f,row[f.name])||'—').join(' · ');
    btn.append(id,title);
    btn.onclick=()=>run(async()=>{
      const history=persistent && model.workflow && model.permissions.includes('write')
        ? await request('/workflow/'+row.id) : null;
      edit(row);
      if (history) displayWorkflow(row,history);
      if (matchMedia('(max-width: 800px)').matches) el('editor').scrollIntoView({block:'start'});
    });
    el('rows').append(btn);
  }
  edit();
}
if (!persistent) el('login').onsubmit=e=>{
  e.preventDefault();
  run(async()=>{
    key=el('key').value.trim();
    model=await request('/model');
    el('title').textContent=label(model.name);
    el('role').textContent=label(model.role);
    el('fields').replaceChildren();
    controls.clear();
    buildFields();
    await refresh();
    el('key').value='';
    el('login').hidden=true;
    el('workspace').hidden=el('exit').hidden=false;
  });
};
el('editor').onsubmit=e=>{
  e.preventDefault();
  run(async()=>{
    await request(selected?'/records/'+selected:'/records',selected?'PUT':'POST',body(),version);
    const result = selected ? 'Changes saved' : 'Record created';
    edit();
    await refresh();
    notice(t(result));
  });
};
el('remove').onclick=()=>run(async()=>{
  if (selected && confirm(t('Delete record')+' #'+selected+'? '+t('This cannot be undone.'))) {
    await request('/records/'+selected,'DELETE',null,version);
    edit();
    await refresh();
    notice(t('Record deleted'));
  }
});
if (!persistent) el('exit').onclick=()=>{ key=''; el('workspace').hidden=true; location.reload(); };
el('refresh').onclick=()=>run(refresh);
el('reset').onclick=()=>{ if (!busy) edit(); };
el('back').onclick=()=>run(()=>{ cursors.pop();return refresh(); });
el('next').onclick=()=>run(()=>{ cursors.push(nextCursor);return refresh(); });
