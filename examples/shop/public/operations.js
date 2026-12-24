// Loaded on demand. The preview supplies tab-local data instead of calling admin APIs.
const count = n => n.toLocaleString('en-US');
const stamp = date => new Date(date).toLocaleString('en-US',{dateStyle:'medium',timeStyle:'short'});
const dayLabel = day => new Date(day).toLocaleDateString('en-US',{month:'short',day:'numeric',timeZone:'UTC'});

function metrics(values) {
  const grid = element('div','','metrics');
  for (const [label,value] of values) {
    const card = element('div');
    card.append(element('small',label),element('strong',value));
    grid.append(card);
  }
  return grid;
}

function choices(label, options) {
  const select = element('select');
  select.setAttribute('aria-label',label);
  for (const [value,text] of options) select.add(new Option(text,value));
  return select;
}

const level = p => p.stock === 0 ? 'Sold out' : p.stock <= p.low_stock ? 'Low stock' : 'In stock';

function stockEditor(p, save) {
  const row = element('details','','stock-row');
  const head = element('summary');
  const name = element('strong',p.name);
  name.append(element('small','Alert at ' + count(p.low_stock) + ' or fewer'));
  const status = element('span',level(p),'stock-state');
  status.dataset.level = level(p);
  head.append(name,element('b',count(p.stock)),status);
  row.append(head);
  row.ontoggle = () => {
    if (!row.open || row.querySelector('form')) return;
    const form = element('form','','fields');
    const inputs = element('div','','pair');
    function number(label,value) {
      const field = element('label',label);
      const input = element('input');
      Object.assign(input,{type:'number',min:0,max:1000000,required:true,value});
      field.append(input);
      inputs.append(field);
      return input;
    }
    const current = number('Units on hand',p.stock);
    const low = number('Alert threshold',p.low_stock);
    const submit = element('button','Save inventory');
    form.append(inputs,element('small','Whole units from 0 to 1,000,000. Set the count available to sell. The alert appears at or below your threshold.'),submit);
    form.onsubmit = event => {
      event.preventDefault();
      save({id:p.id, version:p.version, stock:current.valueAsNumber, low_stock:low.valueAsNumber});
    };
    row.append(form);
    if (p.changes.length) {
      row.append(element('h4','Recent stock changes'));
      for (const move of p.changes) {
        const line = element('div','','ops-line');
        line.append(element('small',stamp(move.at)),element('span',count(move.before)+' → '+count(move.after)));
        row.append(line);
      }
    }
  };
  return row;
}

export async function inventory(target,source) {
  const filter = choices('Stock level',['All stock','Low stock','Sold out','In stock'].map(x => [x,x]));
  const search = element('input');
  search.type = 'search';
  search.placeholder = 'Search variants';
  search.setAttribute('aria-label',search.placeholder);
  const tools = element('div','','ops-tools');
  tools.append(search,filter);
  const result = element('div');
  const title = element('h3','Inventory');
  let list;
  function draw(saved) {
    const query = search.value.trim().toLowerCase();
    const visible = list.filter(p => (filter.value === 'All stock' || level(p) === filter.value) &&
      p.name.toLowerCase().includes(query));
    result.replaceChildren(...visible.map(p => stockEditor(p,change => source.run(async () => {
      await source.save(change);
      await refresh(p.id);
      source.notify(p.name + ' saved.');
      await load();
    }))));
    if (!visible.length) result.append(element('p','No matching variants.'));
    if (saved) (result.children[visible.findIndex(p => p.id === saved)]?.querySelector('summary') || filter).focus();
  }
  async function refresh(saved) {
    list = await source.inventory();
    list.sort((a,b) => (a.stock > a.low_stock) - (b.stock > b.low_stock) || a.stock-b.stock || a.name.localeCompare(b.name));
    const stats = metrics([
      ['On hand',count(list.reduce((sum,p) => sum+p.stock,0))],
      ['Low stock',list.filter(p => level(p)==='Low stock').length],
      ['Sold out',list.filter(p => !p.stock).length]
    ]);
    target.replaceChildren(title,stats,tools,result);
    draw(saved);
  }
  filter.onchange = search.oninput = () => draw();
  await refresh();
}

function trend(daily, start, days) {
  const dates = new Map(daily.map(d => [d.day,d.cents]));
  const peak = Math.max(1,...dates.values());
  const chart = element('div','','sales-chart');
  chart.setAttribute('aria-hidden','true');
  const labels = element('div','','ops-line');
  for (let i=0;i<days;i++) {
    const day = new Date(Date.parse(start)+i*86400000).toISOString().slice(0,10);
    const value = dates.get(day) || 0;
    const bar = element('progress');
    bar.max = peak;
    bar.value = value;
    bar.title = dayLabel(day) + ' · ' + usd(value);
    chart.append(bar);
    if (i===0 || i===days-1) labels.append(element('small',dayLabel(day)));
  }
  const section = element('div','','trend');
  const details = element('details');
  details.append(element('summary','Daily revenue · USD'));
  for (const d of daily) {
    const line = element('div','','ops-line');
    line.append(element('span',dayLabel(d.day)),element('strong',usd(d.cents)));
    details.append(line);
  }
  section.append(chart,labels,details);
  return section;
}

export async function sales(target,source) {
  const range = choices('Reporting period',[7,30,90].map(n => [n,'Last '+n+' days']));
  const head = element('div','','ops-tools');
  head.append(element('h3','Sales'),range);
  const content = element('div');
  async function refresh(days) {
    const data = await source.sales(days);
    const orders = data.daily.reduce((sum,d) => sum+d.orders,0);
    const total = data.daily.reduce((sum,d) => sum+d.cents,0);
    const stats = metrics([['Revenue',usd(total)],['Completed',count(orders)],['Units sold',count(data.units)],
      ['Avg. order',orders ? usd(Math.round(total/orders)) : '—'],['Open',count(data.open)],['Cancelled',count(data.cancelled)]]);
    content.replaceChildren(element('p','Orders placed in this period (UTC). Only completed orders contribute to sales in USD.'),stats);
    if (data.refunded) content.append(element('p','Fully refunded orders excluded from sales: '+count(data.refunded)+'.'));
    if (orders) {
      content.append(element('p','Includes '+usd(data.shipping_cents)+' in delivery fees. Best sellers exclude shipping.'),trend(data.daily,data.start,days),element('h3','Best sellers by units'));
      for (const item of data.top) {
        const line = element('div','','ops-line seller');
        const name = element('strong',item.name);
        name.append(element('small',count(item.units)+(item.units===1 ? ' unit' : ' units')));
        line.append(name,element('strong',usd(item.cents)));
        content.append(line);
      }
    } else content.append(element('p','No completed orders in this period.'));
    if (data.pending?.length) {
      content.append(element('h3','Open demo orders'),element('p','Start processing to end customer cancellation. Complete an order to record sales and award points.'));
      for (const order of data.pending) {
        const line = element('div','','ops-line seller');
        const start = order.status==='placed';
        const finish = element('button',start?'Start processing':'Complete');
        finish.setAttribute('aria-label',(start?'Process order #':'Complete order #') + order.id);
        finish.onclick = () => source.run(async () => {
          if (!start && !confirm('Complete demo order #' + order.id + '? This cannot be undone.')) return;
          source.advance(order);
          await refresh(days);
          range.focus();
        });
        line.append(element('strong','Order #' + order.id + ' · ' + usd(order.total_cents)),finish);
        if (order.payment) line.firstChild.append(element('small',paymentSummary(order)));
        content.append(line);
      }
    }
  }
  range.onchange = () => source.run(async () => {
    const days = Number(range.value);
    range.disabled = true;
    try { await refresh(days); }
    catch (error) { content.replaceChildren(); throw error; }
    finally { range.disabled = false; }
  });
  await refresh(7);
  target.replaceChildren(head,content);
}

export async function promotions(target,source) {
  const today = new Date().toISOString().slice(0,10);
  const form = element('form','','fields promotion-form');
  const inputs = element('div','','pair');
  function field(parent,label,attrs) {
    const wrap = element('label',label);
    const input = element('input');
    Object.assign(input,{required:true,...attrs});
    input.defaultValue = input.value;
    wrap.append(input);
    parent.append(wrap);
    return input;
  }
  const code = field(form,'Promo code',{placeholder:'e.g. SPRING15',maxLength:24,pattern:'[a-zA-Z0-9_\\-]{3,24}',title:'3–24 letters, numbers, underscores or hyphens'});
  const percent = field(inputs,'Discount (%)',{type:'number',min:1,max:90,value:10});
  const minimum = field(inputs,'Min. USD',{type:'number',min:0,max:10000,step:0.01,value:0});
  code.parentElement.append(element('small','3–24 letters A–Z, digits, underscores or hyphens. Try SPRING15.'));
  percent.parentElement.append(element('small','1–90%, whole numbers.'));
  minimum.parentElement.append(element('small','0–10,000 USD. Zero removes the minimum.'));
  form.append(inputs);
  const expiry = field(form,'Valid through (UTC)',{type:'date',min:today,max:'9999-12-31',
    value:new Date(Date.now()+30*86400000).toISOString().slice(0,10)});
  const submit = element('button','Create code');
  const note = element('small','');
  note.setAttribute('role','alert');
  expiry.parentElement.append(element('small','Choose today or a future date. Valid through the end of that day in UTC. Pause a code to stop it earlier.'));
  form.append(submit,note);
  const rows = element('div');
  let list;
  async function refresh() {
    list = await source.promotions();
    rows.replaceChildren();
    for (const p of list) {
      const line = element('div','','ops-line seller');
      const name = element('strong',p.code+' · '+p.percent+'% off');
      name.append(element('small',(p.minimum_cents ? usd(p.minimum_cents)+' minimum · ' : '')+'Through '+p.expires+' UTC'));
      const toggle = element('button',p.active ? 'Pause' : 'Resume','plain');
      toggle.onclick = () => source.run(async () => {
        await source.offer({...p,active:!p.active});
        await refresh();
      });
      line.append(name,p.expires < today ? element('small','Expired') : toggle);
      rows.append(line);
    }
    if (!list.length) rows.textContent = 'No promo codes yet.';
  }
  form.onsubmit = event => {
    event.preventDefault();
    const key = code.value.toUpperCase();
    if (list.some(p => p.code === key)) {
      note.textContent = 'That code already exists. Choose a new one.';
      code.focus();
      return;
    }
    source.run(async () => {
      await source.offer({code:key,percent:percent.valueAsNumber,minimum_cents:Math.round(minimum.valueAsNumber*100),expires:expiry.value,active:true});
      form.reset();
      note.textContent = key+' created.';
      await refresh();
    });
  };
  await refresh();
  target.replaceChildren(element('h3','Promotions'),form,rows);
}

async function brandImage(file,side) {
  if (!['image/png','image/jpeg'].includes(file.type) || !file.size || file.size>1048576) throw Error();
  const bitmap = await createImageBitmap(file);
  try {
    if (bitmap.width>1600 || bitmap.height>1600) throw Error();
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = side;
    const scale = side/Math.max(bitmap.width,bitmap.height);
    const w = bitmap.width*scale, h = bitmap.height*scale;
    canvas.getContext('2d').drawImage(bitmap,(side-w)/2,(side-h)/2,w,h);
    return canvas.toDataURL('image/png').split(',')[1];
  } finally { bitmap.close(); }
}

export async function storefront(target,source) {
  let settings = await source.settings();
  const form = $('#store-template').content.firstElementChild.cloneNode(true);
  const note = form.querySelector('[role=status]');
  const submit = form.querySelector('button');
  for (const input of form.elements) if (input.name) input.value = settings[input.name];
  const marks = {};
  for (const [key,title,side,hint] of [
    ['logo','Store logo',192,'Try a square 512 × 512 px logo with a transparent background.'],
    ['icon','Browser icon',64,'Try a simple 128 × 128 px square. Avoid fine text.']
  ]) {
    const box = element('div','','brand-upload');
    const label = element('strong',title);
    const image = new Image(46,46);
    image.alt = title+' preview';
    const input = element('input');
    Object.assign(input,{type:'file',accept:'image/png,image/jpeg',hidden:true});
    const choose = element('button','Choose '+(key==='logo'?'logo':'icon'),'plain');
    const reset = element('button','Reset','plain');
    reset.setAttribute('aria-label','Reset '+key);
    choose.type = reset.type = 'button';
    choose.onclick = () => input.click();
    function preview(value) {
      marks[key] = value || '';
      image.src = value ? 'data:image/png;base64,'+value : '/assets/brand/shanraq.svg';
      reset.disabled = !value;
      input.value = '';
    }
    reset.onclick = () => preview('');
    input.onchange = async () => {
      if (!input.files.length) return;
      note.textContent = '';
      submit.disabled = choose.disabled = reset.disabled = true;
      try { preview(await brandImage(input.files[0],side)); }
      catch {
        preview(marks[key]);
        note.textContent = title+' unchanged. Use PNG or JPEG up to 1 MiB and 1600 × 1600 px.';
        note.scrollIntoView({block:'nearest'});
      } finally {
        choose.disabled = false;
        submit.disabled = !!form.querySelector('.choose-mark:disabled');
      }
    };
    choose.classList.add('choose-mark');
    preview(settings[key]);
    const controls = element('div','','options');
    controls.append(image,choose,reset,input);
    box.append(label,controls,element('small',hint+' PNG or JPEG, up to 1 MiB and 1600 × 1600 px. Fits inside '+side+' × '+side+' px without cropping.'));
    form.querySelector('.brand-files').append(box);
  }
  form.onsubmit = event => {
    event.preventDefault();
    if (submit.disabled) return;
    source.run(async () => {
      const data = Object.fromEntries(new FormData(form));
      for (const k of ['name','headline','intro']) data[k] = data[k].trim();
      if (!data.name || !data.headline || !data.intro) {
        note.textContent = 'Enter a name, headline and introduction.';
        return;
      }
      submit.disabled = true;
      try {
        settings = await source.saveStore({...data,...marks,version:settings.version});
        applyStorefront(settings);
        render();
        note.textContent = 'Storefront saved.';
        note.scrollIntoView({block:'nearest'});
      } finally { submit.disabled = false; }
    });
  };
  target.replaceChildren(element('h3','Storefront'),form);
}

async function sample(name) {
  const response = await fetch((base || '/api/admin')+'/'+name+'.txt?v=payments-13',{cache:'no-store'});
  if (!response.ok) throw Error();
  return response.text();
}

export async function documents(target,source) {
  const docs = await source.documents();
  const guide = element('button','Owner guide ↗','plain');
  guide.onclick = () => source.run(async () => readDocument('Owner guide',await sample('owner')));
  const header = element('div','','panel-head');
  header.append(element('h3','Store documents'),guide);
  const kind = choices('Document',Object.entries(policyTitles));
  const text = element('textarea');
  Object.assign(text,{rows:9,maxLength:20000,placeholder:'Start with a sample or write your own policy.'});
  text.setAttribute('aria-label','Document text');
  const counter = element('small');
  const status = element('small');
  status.setAttribute('role','status');
  const tools = element('div','','options');
  const actions = element('div','','options');
  function action(parent,label,task,primary=false) {
    const button = element('button',label,primary?'':'plain');
    button.onclick = () => source.run(async () => {
      editor.disabled = true;
      try { await task(); }
      finally { editor.disabled = false; }
    });
    parent.append(button);
    return button;
  }
  const editor = element('fieldset','','documents');
  const current = () => docs[kind.value];
  const dirty = () => current().draft !== text.value;
  function update(message='') {
    const doc = current();
    editor.toggleAttribute('data-unsaved',dirty());
    counter.textContent = text.value.length.toLocaleString('en-US')+' / 20,000 · Plain text';
    const unfinished = /[\[\]]/.test(text.value);
    save.disabled = !dirty() || !text.value.trim();
    publish.disabled = dirty() || !text.value.trim() || unfinished || doc.published === text.value;
    withdraw.hidden = !doc.published;
    preview.disabled = !text.value.trim();
    status.textContent = [message,doc.published ? 'Published '+stamp(doc.published_at)+'.' : 'Private draft.',
      unfinished ? 'Replace all [placeholders] and remove brackets before publishing.' :
      dirty() ? 'Unsaved edits. Save the draft before publishing.' : ''].filter(Boolean).join(' ');
  }
  function open() {
    text.value = current().draft;
    update();
  }
  let selected = kind.value;
  kind.onchange = () => {
    const next = kind.value;
    kind.value = selected;
    if (dirty() && !confirm('Discard unsaved edits?')) return;
    kind.value = selected = next;
    open();
  };
  text.oninput = () => update();
  action(tools,'Load sample',async () => {
    if (text.value && !confirm('Replace this text with the sample? The published copy stays unchanged.')) return;
    text.value = (await sample(kind.value)).trim().replaceAll('[Store name]',()=>storeName);
    update();
  });
  const preview = action(tools,'Preview',() => readDocument(policyTitles[kind.value],text.value));
  async function change(action) {
    if (action==='publish' && !confirm('Publish the reviewed draft in the store footer?')) return;
    if (action==='withdraw' && !confirm('Remove this document from the footer? Your draft will remain.')) return;
    const doc = await source.editDocument({kind:kind.value,version:current().version,action,text:text.value.trim()});
    docs[kind.value] = doc;
    if (action!=='withdraw') text.value = doc.draft;
    showPolicies(Object.fromEntries(Object.entries(docs).map(([k,d]) => [k,d.published])));
    update(action==='save'?'Draft saved.':action==='withdraw'?'Removed from footer.':'Footer updated.');
  }
  const save = action(actions,'Save draft',() => change('save'));
  const publish = action(actions,'Publish',() => change('publish'),true);
  const withdraw = action(actions,'Unpublish',() => change('withdraw'));
  editor.append(kind,tools,text,counter,status,actions);
  target.replaceChildren(header,element('p','Adapt each sample to your business and local law. Obtain legal review before going live. Only published copies appear in the footer.'),editor);
  open();
}

export async function checkout(target,source) {
  let rules = await source.checkout();
  const form = $('#checkout-template').content.firstElementChild.cloneNode(true);
  const fields = form.elements;
  const note = form.querySelector('[role=status]');
  const switches = ['pickup','delivery','card','on_receipt'];
  const amounts = ['fee_cents','free_from_cents'];
  for (const key of switches) fields[key].checked = rules[key];
  for (const key of amounts) fields[key].value = (rules[key]/100).toFixed(2);
  fields.address.value = rules.address;
  fields.days.value = rules.days;
  function update() {
    note.textContent = '';
    fields.address.required = fields.pickup.checked;
    fields.pickup.setCustomValidity(fields.pickup.checked || fields.delivery.checked ? '' : 'Enable pickup or delivery.');
    fields.card.setCustomValidity(fields.card.checked || fields.on_receipt.checked ? '' : 'Enable at least one payment method.');
    fields.address.setCustomValidity(fields.pickup.checked && !fields.address.value.trim() ? 'Enter the pickup location.' : '');
  }
  form.oninput = update;
  update();
  form.onsubmit = event => {
    event.preventDefault();
    const data = {version:rules.version,address:fields.address.value.trim(),days:fields.days.valueAsNumber};
    for (const key of switches) data[key] = fields[key].checked;
    for (const key of amounts) data[key] = Math.round(fields[key].valueAsNumber*100);
    source.run(async () => {
      const submit = form.querySelector('button');
      submit.disabled = true;
      try {
        rules = await source.saveCheckout(data);
        checkoutRules = rules;
        note.textContent = 'Checkout saved. Try a new order to check the rates.';
        note.scrollIntoView({block:'nearest'});
      } finally { submit.disabled = false; }
    });
  };
  target.replaceChildren(form);
}

function customerRow(customer,source,onReset) {
  const {username,completed,spent,last_purchase} = customer;
  const row = element('details','','stock-row customer-row');
  const head = element('summary');
  const name = element('strong',username);
  const caption = element('small');
  const describe = () => {
    caption.textContent = count(completed)+' completed'+(customer.personal ? ' · '+customer.personal+'% personal' : '');
  };
  describe();
  name.append(caption);
  head.append(name,element('b',usd(spent)),
    element('span',completed>1 ? 'Repeat' : completed ? 'First order' : 'New','stock-state'));
  const form = element('form','','fields');
  const pair = element('div','','pair');
  const label = element('label','Personal discount (%)');
  const input = element('input');
  Object.assign(input,{type:'number',required:true,min:0,max:50,step:1,value:customer.personal});
  const save = element('button','Save discount');
  const note = element('small','');
  note.setAttribute('role','status');
  label.append(input);
  pair.append(label,save);
  form.append(pair,element('small','Enter 0–50 in whole numbers. Use 0 to remove. Only the highest personal, tier or promo rate applies to new orders.'),note);
  form.onsubmit = event => {
    event.preventDefault();
    source.run(async () => {
      note.textContent = '';
      const next = await source.saveCustomer({username,version:customer.version,personal:input.valueAsNumber});
      Object.assign(customer,next);
      input.value = next.personal;
      describe();
      note.textContent = next.personal ? 'Saved · '+next.personal+'% for '+username : 'Personal discount removed.';
      if (!next.personal) await onReset();
    });
  };
  input.oninput = () => { note.textContent = ''; };
  row.append(head);
  if (last_purchase) row.append(element('small','Latest purchase · '+stamp(last_purchase),'customer-date'));
  const workspace = element('div','','customer-workspace');
  const history = element('div');
  const older = element('button','View order history','plain');
  let before = '';
  older.onclick = () => source.run(async () => {
    const orders = await source.customerOrders(username,before);
    if (!before) history.append(element('h4','Order history'));
    if (!orders.length) history.append(element('small',before ? 'No earlier orders.' : 'No orders yet.'));
    for (const order of orders) history.append(orderReceipt(order));
    older.hidden = orders.length<20;
    older.textContent = 'Older orders';
    before = orders.at(-1)?.id;
  });
  workspace.append(form,history,older);
  row.append(workspace);
  return row;
}

export async function customers(target,source) {
  const overview = element('div','','customer-overview');
  const tools = element('form','','customer-tools');
  const search = element('input');
  Object.assign(search,{type:'search',placeholder:'Search by username',maxLength:64});
  search.setAttribute('aria-label',search.placeholder);
  const segment = choices('Customer segment',[['','All accounts'],['new','No purchases'],['once','One purchase'],
    ['repeat','Repeat buyers'],['personal','Personal discount']]);
  tools.append(search,segment,element('button','Search'));
  const result = element('div');
  const more = element('button','More customers','plain');
  let filters,after;
  async function loadPage(append=false) {
    const next = append ? filters : {q:search.value.trim(),segment:segment.value};
    let data;
    segment.disabled = true;
    try {
      data = await source.customers({...next,after:append ? after : ''});
    } catch (error) {
      if (filters) {
        segment.value = filters.segment;
        search.value = filters.q;
      }
      throw error;
    } finally {
      segment.disabled = false;
    }
    filters = next;
    const rate = data.buyers ? (100*data.repeat/data.buyers).toLocaleString('en-US',{maximumFractionDigits:1})+'%' : '—';
    overview.replaceChildren(metrics([['Accounts',count(data.total)],['Buyers',count(data.buyers)],
      ['Repeat buyers',count(data.repeat)],['Repeat rate',rate]]),
      element('small','All active accounts · Repeat rate is the share of buyers with two or more completed orders. Spending excludes shipping.'));
    if (!append) result.replaceChildren();
    for (const customer of data.rows) {
      result.append(customerRow(customer,source,async () => {
        if (filters.segment !== 'personal') return;
        await loadPage();
        source.notify('Personal discount removed for '+customer.username+'.');
        segment.focus();
      }));
    }
    if (!result.childElementCount) result.append(element('p','No matching accounts. Try another username or segment.'));
    more.hidden = !data.more;
    after = data.rows.at(-1)?.username;
  }
  tools.onsubmit = event => {
    event.preventDefault();
    source.run(() => loadPage());
  };
  segment.onchange = () => tools.requestSubmit();
  search.onsearch = () => { if (!search.value && filters?.q) tools.requestSubmit(); };
  more.onclick = () => source.run(() => loadPage(true));
  await loadPage();
  target.replaceChildren(element('h3','Customers'),overview,tools,result,more);
}

function parseAttributes(text) {
  const rows = [], names = new Set();
  for (const line of text.split('\n').filter(s=>s.trim())) {
    const colon = line.indexOf(':');
    const name = line.slice(0,colon).trim(), value = line.slice(colon+1).trim();
    if (colon<1 || !name || !value || name.length>40 || value.length>100 ||
        rows.length>=8 || names.has(name.toLowerCase())) return null;
    names.add(name.toLowerCase());
    rows.push({name,value});
  }
  return rows;
}

async function galleryData(file) {
  if (file.size>384*1024 || !['image/jpeg','image/png'].includes(file.type)) throw Error();
  const image = await createImageBitmap(file);
  try {
    if (image.width>1600 || image.height>1600) throw Error();
    return await new Promise((resolve,reject)=>{
      const reader = new FileReader();
      reader.onload = ()=>resolve(reader.result.split(',')[1]);
      reader.onerror = reject;
      reader.readAsDataURL(file);
    });
  } finally { image.close(); }
}

export async function catalog(target,source) {
  const form = $('#catalog-template').content.firstElementChild.cloneNode(true);
  const f = form.elements, preview = form.querySelector('.listing-preview');
  const slots = form.querySelector('.gallery-slots'), status = form.querySelector('[role=status]');
  let items, current, remove;
  function suggestions(id,values) {
    form.querySelector(id).replaceChildren(...[...new Set(values.filter(Boolean))].sort().map(v=>new Option(v,v)));
  }
  function update() {
    suggestions('#subgroups',items.filter(p=>p.category===f.category.value.trim()).map(p=>p.listing?.subcategory));
    preview.querySelector('small').textContent = productURL({...current,listing:{slug:f.slug.validity.valid ? f.slug.value : ''}});
    preview.querySelector('strong').textContent = f.title.value.trim() || itemName(current)+' · '+storeName;
    preview.querySelector('p').textContent = f.description.value.trim() || current.description.slice(0,160);
  }
  function drawSlots() {
    slots.replaceChildren();
    for (let i=0;i<3;i++) {
      const slot = element('div','','gallery-slot');
      const src = remove[i] ? '' : galleryURL(current,i);
      const input = element('input');
      input.type = 'file';
      input.accept = 'image/jpeg,image/png';
      const label = element('label','Photo '+(i+1));
      const picker = element('span',src ? 'Replace photo' : 'Choose photo','photo-picker');
      const filename = element('small','');
      input.onchange = () => { filename.textContent = input.files[0]?.name || ''; };
      label.append(input,picker,filename);
      slot.append(label);
      if (src) {
        const img = new Image();
        img.src = src;
        img.alt = 'Photo '+(i+1);
        slot.prepend(img);
        const clear = element('button','Remove','plain');
        clear.type = 'button';
        clear.onclick = () => {
          input.value = '';
          filename.textContent = '';
          picker.textContent = 'Choose photo';
          remove[i] = true;
          img.remove();
          clear.remove();
          form.dataset.unsaved = '';
          status.textContent = 'Save to remove the photo.';
        };
        slot.append(clear);
      }
      slots.append(slot);
    }
  }
  function select(p) {
    current = p;
    f.sku.value = p.id;
    f.category.value = p.category;
    for (const key of ['subcategory','title','description','slug']) f[key].value = p.listing?.[key] || '';
    f.attributes.value = (p.listing?.attributes || []).map(a=>a.name+': '+a.value).join('\n');
    f.attributes.setCustomValidity('');
    remove = [false,false,false];
    drawSlots();
    update();
    status.textContent = '';
    delete form.dataset.unsaved;
  }
  async function refresh(id) {
    items = (await source.catalog()).filter(p=>!p.archived);
    const activeParents = new Set(items.filter(p=>!p.parent_id).map(p=>p.id));
    items = items.filter(p=>!p.parent_id || activeParents.has(p.parent_id));
    if (!items.length) {
      target.replaceChildren(element('p','Add or restore a product in Products first.'));
      return;
    }
    f.sku.replaceChildren(...items.map(p=>new Option(itemName(p)+' · #'+p.id,p.id)));
    suggestions('#groups',items.map(p=>p.category));
    select(items.find(p=>p.id===id) || items[0]);
  }
  form.oninput = event => {
    if (event.target===f.sku) return;
    form.dataset.unsaved = '';
    status.textContent = '';
    f.attributes.setCustomValidity('');
    update();
  };
  f.sku.onchange = () => {
    if (!canLeaveDocuments(form.parentNode)) { f.sku.value = current.id; return; }
    select(items.find(p=>p.id===Number(f.sku.value)));
  };
  form.onsubmit = event => {
    event.preventDefault();
    const attributes = parseAttributes(f.attributes.value);
    if (!attributes) {
      f.attributes.setCustomValidity('Use up to 8 unique names. Follow the name: value format and length limits.');
      f.attributes.reportValidity();
      return;
    }
    const listing = {attributes,slug:f.slug.value,title:f.title.value.trim(),description:f.description.value.trim().replace(/\s+/g,' '),subcategory:f.subcategory.value.trim()};
    const {id,version} = current;
    const category = f.category.value.trim();
    if (!category) { status.textContent='Enter a category.'; f.category.focus(); return; }
    source.run(async () => {
      const controls = [...f];
      controls.forEach(node=>node.disabled=true);
      try {
        status.textContent = 'Saving…';
        let photos;
        try {
          photos = await Promise.all([...slots.querySelectorAll('input')].map(input=>input.files.length ? galleryData(input.files[0]) : null));
        } catch {
          status.textContent = 'Choose a valid JPEG or PNG up to 384 KiB and 1600 × 1600 px.';
          return;
        }
        status.textContent = '';
        await source.saveListing({id,version,category,listing,photos,remove:remove.map((flag,i)=>flag && !photos[i])});
        delete form.dataset.unsaved;
        await load();
        if (!target.contains(form)) return;
        await refresh(id);
        status.textContent = 'Listing saved.';
      } finally { controls.forEach(node=>node.disabled=false); }
    });
  };
  target.replaceChildren(form);
  await refresh();
}

const eventNames = {captured:'Captured',due:'Due',void:'Voided',refunded:'Refunded'};
const refundReasons = {returned:'Items returned',duplicate:'Duplicate order',service:'Service issue'};

function paymentRow(order,source,refresh) {
  const row = element('details','','stock-row payment-row');
  const head = element('summary');
  const title = element('strong','Order #'+order.id);
  const method = order.payment==='card'?'Demo card':'Pay on receipt';
  title.append(element('small',order.status==='refunded'?method:method+' · '+order.status));
  const kind = order.events.at(-1).kind;
  const state = element('span',eventNames[kind],'order-status');
  state.dataset.status = kind==='captured'?'completed':kind;
  head.append(title,element('b',usd(order.total_cents)),state);
  row.append(head);
  for (const event of order.events) {
    const line = element('div','','payment-event');
    const text = element('strong',eventNames[event.kind]);
    const reason = event.reason==='cancelled'?'Order cancelled':refundReasons[event.reason];
    text.append(element('small',[event.created && stamp(event.created),event.actor || 'Imported',reason].filter(Boolean).join(' · ')));
    line.append(text,element('b',usd(event.amount_cents)));
    row.append(line);
  }
  if (order.status==='completed' && kind==='captured') {
    const form = element('form');
    const reason = choices('Refund reason',[['','Choose a reason'],...Object.entries(refundReasons)]);
    reason.required = true;
    const label = element('label','Refund reason');
    label.append(reason);
    const submit = element('button','Refund '+usd(order.total_cents));
    form.append(element('small','Full simulated refund including shipping. This reverses sales and points. Adjust stock separately after inspecting a return.'),label,submit);
    form.onsubmit = e => {
      e.preventDefault();
      if (submit.disabled || !confirm('Refund '+usd(order.total_cents)+' for order #'+order.id+'? This simulation cannot be undone.')) return;
      submit.disabled = true;
      source.run(async () => {
        try {
          await source.refund({id:order.id,reason:reason.value,expected_total_cents:order.total_cents});
          source.notify('Simulated refund of '+usd(order.total_cents)+' recorded for order #'+order.id+'.');
          await refresh(order.id);
        } finally { submit.disabled = false; }
      });
    };
    row.append(form);
  } else if (order.status==='placed' || order.status==='processing') {
    row.append(element('small','Cancel an open order to reverse its payment. Full refunds are available after completion.'));
  }
  return row;
}

export async function payments(target,source) {
  const panel = element('div','','payments');
  const totals = element('div');
  const list = element('div');
  const pager = element('div','','payment-pages');
  const back = [];
  let cursor;
  panel.append(element('h3','Payments'),element('p','Simulation only · All time in USD, including shipping. No money moves.'),totals,
    element('p','Net is captured payments minus refunds. Sales counts completed orders only.'),
    element('h4','Payment history'),list,pager);
  target.replaceChildren(panel);
  async function refresh(expand) {
    const data = await source.payments(cursor);
    totals.replaceChildren(metrics([['Captured',usd(data.captured_cents)],['Refunded',usd(data.refunded_cents)],
      ['Net',usd(data.net_cents)],['Due',usd(data.due_cents)]]));
    list.replaceChildren();
    for (const order of data.orders) {
      const row = paymentRow(order,source,refresh);
      row.open = order.id===expand;
      list.append(row);
    }
    if (!data.orders.length) list.append(element('p',cursor?'No older payments.':'No payments yet. Place a demo order to see it here.'));
    pager.replaceChildren();
    function page(title,move) {
      const button = element('button',title,'plain');
      button.onclick = () => source.run(async () => {
        move();
        await refresh();
        list.scrollIntoView({block:'nearest'});
      });
      pager.append(button);
    }
    if (back.length) page('Newer',() => { cursor=back.pop(); });
    if (data.more) page('Older',() => { back.push(cursor); cursor=data.orders.at(-1).id; });
  }
  await refresh();
}
