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
    form.append(inputs,submit);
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
    if (orders) {
      content.append(trend(data.daily,data.start,days),element('h3','Best sellers by units'));
      for (const item of data.top) {
        const line = element('div','','ops-line seller');
        const name = element('strong',item.name);
        name.append(element('small',count(item.units)+(item.units===1 ? ' unit' : ' units')));
        line.append(name,element('strong',usd(item.cents)));
        content.append(line);
      }
    } else content.append(element('p','No completed orders in this period.'));
    if (data.pending?.length) {
      content.append(element('h3','Open demo orders'),element('p','Complete an order to see its sales. This ends the cancellation period.'));
      for (const order of data.pending) {
        const line = element('div','','ops-line seller');
        const finish = element('button','Complete');
        finish.setAttribute('aria-label','Complete order #' + order.id);
        finish.onclick = () => source.run(async () => {
          if (!confirm('Complete demo order #' + order.id + '? This cannot be undone.')) return;
          source.complete(order);
          await refresh(days);
          range.focus();
        });
        line.append(element('strong','Order #' + order.id + ' · ' + usd(order.total_cents)),finish);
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
  form.append(inputs);
  const expiry = field(form,'Valid through (UTC)',{type:'date',min:today,max:'9999-12-31',
    value:new Date(Date.now()+30*86400000).toISOString().slice(0,10)});
  const submit = element('button','Create code');
  const note = element('small','');
  note.setAttribute('role','alert');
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
