// The public walkthrough is a tab-local simulation. It never posts to the site.
function cartStorage() { return sessionStorage; }
const demoTeas = [
  {id:1,name:'Morning Assam',origin:'India · Black tea',cents:1200,stock:12,description:'A bold, malty black tea. Steep for 4 minutes at 95°C.'},
  {id:2,name:'Jasmine Mist',origin:'China · Green tea',cents:1450,stock:8,description:'Delicate green tea scented with jasmine. Steep for 2 minutes at 80°C.'},
  {id:3,name:'Amber Rooibos',origin:'South Africa · Herbal',cents:1050,stock:5,description:'Naturally caffeine-free with a honeyed finish. Steep for 5 minutes at 100°C.'}
];
demoTeas.forEach((p,i) => Object.assign(p,{category:['Black tea','Green tea','Herbal'][i],variant:'100 g',sale_cents:p.cents}));
demoTeas.push(
  {...demoTeas[0],id:4,parent_id:1,variant:'250 g',cents:2700,sale_cents:2430,discount:10,stock:4},
  {...demoTeas[1],id:5,parent_id:2,variant:'250 g',cents:3250,sale_cents:3250,stock:4},
  {...demoTeas[2],id:6,parent_id:3,variant:'250 g',cents:2350,sale_cents:2350,stock:3}
);
let demo = {orders:[], products:demoTeas, promotions:[
  {code:'TEA10',percent:10,minimum_cents:0,expires:new Date(Date.now()+30*86400000).toISOString().slice(0,10),active:true}
]};
try {
  const saved = JSON.parse(sessionStorage.getItem('tea-preview'));
  if (saved) {
    // Refresh sample descriptions and sizes without resetting stock or receipts.
    demo.orders = saved.orders;
    if (saved.promotions) demo.promotions = saved.promotions;
    for (const p of demo.products) {
      const old = saved.products.find(old => old.id === p.id);
      p.stock = old?.stock ?? p.stock;
      p.low_stock = old?.low_stock;
      p.changes = old?.changes;
    }
  }
} catch {}
function persistDemo() {
  try { sessionStorage.setItem('tea-preview',JSON.stringify(demo)); } catch {}
}
function setStock(p,stock) {
  if (stock === p.stock) return;
  const move = {at:new Date().toISOString(),before:p.stock,after:stock};
  p.changes = [move,...(p.changes || [])].slice(0,5);
  p.stock = stock;
}

function getRewards() {
  const balance = {spent:0,points:0};
  for (const order of demo.orders) {
    if (!order.lines || order.status === 'cancelled') continue;
    balance.points -= order.redeemed || 0;
    if (order.status === 'completed') {
      balance.spent += order.total_cents;
      balance.points += Math.floor(order.total_cents/100);
    }
  }
  return balance;
}

function findOffer(code) {
  const p = demo.promotions.find(p => p.code === code);
  if (!p?.active || p.expires < new Date().toISOString().slice(0,10)) throw Error('invalid_promotion');
  return p;
}

function demoHint() {
  try { findOffer('TEA10'); return 'Try TEA10 for 10% off.'; }
  catch { return ''; }
}

function getCatalog() { return demo.products; }
function submitOrder(request) {
  const prior = demo.orders.find(o => o.request_id === request.request_id);
  if (prior) return Response.json(prior);
  const updated = demo.products.map(p => ({...p}));
  let amount = 0;
  for (const line of request.lines) {
    const p = updated.find(p => p.id === line.id);
    if (!p || !Number.isInteger(line.quantity) || line.quantity < 1 || p.stock < line.quantity)
      return Response.json({error:'stock_unavailable'},{status:409});
    amount += line.quantity * p.sale_cents;
    setStock(p,p.stock-line.quantity);
  }
  let promotion;
  try { if (request.promo) promotion = findOffer(request.promo); }
  catch { return Response.json({error:'invalid_promotion'},{status:422}); }
  if (amount < promotion?.minimum_cents) return Response.json({error:'promotion_minimum'},{status:422});
  const quote = offerPrice(amount,getRewards(),promotion,!!request.redeem);
  if (quote.redeemed !== (request.redeem || 0)) return Response.json({error:'invalid_points'},{status:422});
  if (request.expected_total_cents !== quote.total_cents) return Response.json({error:'price_changed'},{status:409});
  let gross = 0, allocated = 0;
  const receipt = {id:demo.orders.length+1,...quote,promo:request.promo,request_id:request.request_id,
    status:'placed', created:new Date().toISOString(), delivery:request.delivery,
    lines:[...request.lines].sort((a,b) => a.id-b.id).map(line => {
      const p = updated.find(p => p.id === line.id);
      gross += line.quantity*sale(p);
      const next = Math.floor(gross*(amount-quote.total_cents)/amount);
      const savings = next-allocated;
      allocated = next;
      return {...line,name:itemName(p),cents:sale(p),savings};
    })};
  demo.products = updated;
  demo.orders.unshift(receipt);
  persistDemo();
  return Response.json(receipt);
}

const historyButton = $('#account');
historyButton.hidden = historyButton.disabled = false;
historyButton.textContent = 'Orders';
historyButton.onclick = () => {
  $('#review').hidden = true;
  $('#receipt').hidden = true;
  const history = document.createElement('div');
  const head = element('div','','panel-head');
  const title = element('h2','Demo orders');
  title.id = 'history-title';
  const dismiss = element('button','×','plain history-close');
  dismiss.setAttribute('aria-label','Close');
  dismiss.onclick = () => dialog.close();
  head.append(title,dismiss);
  const note = document.createElement('p');
  note.textContent = demo.orders.length ? 'Visible only in this tab.' : 'No orders yet. Try checkout to see a receipt here.';
  note.setAttribute('role','status');
  const card = rewardCard(getRewards());
  history.append(head,note,card);
  for (const order of demo.orders) {
    const row = orderReceipt(order);
    history.append(row);
    if (!order.lines) continue;
    const actions = element('div','','options');
    actions.append(buyAgain(order,dialog));
    if (order.status === 'placed') {
      const cancel = element('button','Cancel order','plain');
      cancel.onclick = async () => {
        if (order.status !== 'placed' || !confirmCancellation(order)) return;
        order.status = 'cancelled';
        for (const line of order.lines) {
          const p = demo.products.find(p => p.id === line.id);
          setStock(p,p.stock+line.quantity);
        }
        persistDemo();
        card.replaceChildren(...rewardCard(getRewards()).childNodes);
        history.querySelector('.reorder-note')?.remove();
        const replacement = orderReceipt(order);
        cancel.remove();
        replacement.append(actions);
        row.replaceWith(replacement);
        message.textContent = note.textContent = 'Order #' + order.id + ' cancelled.';
        await load();
        actions.firstChild.focus();
      };
      actions.append(cancel);
    }
    row.append(actions);
  }
  const close = element('button','Continue shopping','plain history-return');
  close.onclick = dismiss.onclick;
  history.append(close);
  dialog.append(history);
  dialog.setAttribute('aria-labelledby',title.id);
  dialog.removeAttribute('aria-describedby');
  dialog.addEventListener('close',() => history.remove(),{once:true});
  dialog.showModal();
  dismiss.focus();
  dialog.scrollTop = 0;
};
// A restored history entry may predate a purchase on a product page.
window.addEventListener('pageshow',event => { if (event.persisted) location.reload(); });
restoreCart();
load().then(() => { message.textContent = ''; });

// Rebuild reports from the tab's receipts. Legacy text-only orders lack line data.
function demoSales(days) {
  const today = new Date().toISOString().slice(0,10);
  const start = new Date(Date.parse(today)-(days-1)*86400000).toISOString().slice(0,10);
  const daily = new Map(), sold = new Map(), pending = [];
  let cancelled = 0, units = 0;
  for (const order of demo.orders) {
    const day = order.created?.slice(0,10);
    if (!day || day < start || day > today || !order.lines) continue;
    if (order.status === 'cancelled') { cancelled++; continue; }
    if (order.status !== 'completed') { pending.push(order); continue; }
    const entry = daily.get(day) || {day,orders:0,cents:0};
    entry.orders++;
    entry.cents += order.total_cents;
    daily.set(day,entry);
    for (const line of order.lines) {
      const p = sold.get(line.id) || {id:line.id,name:line.name,units:0,cents:0};
      units += line.quantity;
      p.units += line.quantity;
      p.cents += line.quantity * line.cents - (line.savings || 0);
      sold.set(line.id,p);
    }
  }
  return {start,open:pending.length,cancelled,pending,units,
    daily:[...daily.values()].sort((a,b) => a.day.localeCompare(b.day)),
    top:[...sold.values()].sort((a,b) => b.units-a.units || b.cents-a.cents || a.id-b.id).slice(0,5)};
}

const manage = element('button','Demo manager','plain');
manage.id = 'manage';
manage.setAttribute('aria-haspopup','dialog');
$('aside').append(manage);
manage.onclick = async () => {
  const panel = element('dialog','','manager');
  const head = element('div','','panel-head');
  const title = element('h2','Demo manager');
  title.id = 'manager-title';
  panel.setAttribute('aria-labelledby',title.id);
  const close = element('button','×','plain history-close');
  close.setAttribute('aria-label','Close');
  close.onclick = () => panel.close();
  head.append(title,close);
  const tabs = element('div','','ops-tabs');
  const content = element('div');
  const feedback = element('p');
  feedback.setAttribute('role','status');
  panel.append(head,element('p','Changes and sales stay in this tab.'),tabs,feedback,content);
  document.body.append(panel);
  panel.onclose = () => panel.remove();
  panel.showModal();
  const source = {
    run:async task => {
      feedback.textContent = '';
      try { await task(); }
      catch { feedback.textContent = 'Could not load the demo. Please reload and try again.'; }
    },
    notify:text => { feedback.textContent = text; },
    inventory:() => demo.products.map(p => ({...p,name:itemName(p),changes:p.changes || [],low_stock:p.low_stock ?? 3})),
    save:change => {
      const p = demo.products.find(item => item.id === change.id);
      setStock(p,change.stock);
      p.low_stock = change.low_stock;
      persistDemo();
    },
    promotions:() => demo.promotions,
    offer:offer => {
      const current = demo.promotions.find(p => p.code === offer.code);
      if (current) current.active = offer.active;
      else demo.promotions.unshift(offer);
      persistDemo();
    },
    sales:demoSales,
    complete:order => { order.status = 'completed'; persistDemo(); }
  };
  await source.run(async () => {
    const ops = await import(base + '/operations.js?v=rewards-5');
    for (const [label,display] of [['Inventory',ops.inventory],['Sales',ops.sales],['Promotions',ops.promotions]]) {
      const tab = element('button',label,'plain');
      tab.onclick = () => source.run(async () => {
        for (const other of tabs.children) other.setAttribute('aria-pressed',tab === other);
        await display(content,source);
      });
      tabs.append(tab);
    }
    tabs.firstChild.click();
  });
};
