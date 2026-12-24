// The public walkthrough is a tab-local simulation. It never posts to the site.
function cartStorage() { return sessionStorage; }
const demoTeas = [
  {id:1,name:'Morning Assam',origin:'India · Black tea',cents:1200,stock:12,description:'A bold, malty black tea. Steep for 4 minutes at 95°C.'},
  {id:2,name:'Jasmine Mist',origin:'China · Green tea',cents:1450,stock:8,description:'Delicate green tea scented with jasmine. Steep for 2 minutes at 80°C.'},
  {id:3,name:'Amber Rooibos',origin:'South Africa · Herbal',cents:1050,stock:5,description:'Naturally caffeine-free with a honeyed finish. Steep for 5 minutes at 100°C.'}
];
demoTeas.forEach((p,i) => Object.assign(p,{
  category:['Black tea','Green tea','Herbal'][i], variant:'100 g', sale_cents:p.cents,
  photo:base + '/' + ['assam','jasmine','rooibos'][i] + '.webp'
}));
demoTeas.push(
  {...demoTeas[0],id:4,parent_id:1,variant:'250 g',cents:2700,sale_cents:2430,discount:10,stock:4},
  {...demoTeas[1],id:5,parent_id:2,variant:'250 g',cents:3250,sale_cents:3250,stock:4},
  {...demoTeas[2],id:6,parent_id:3,variant:'250 g',cents:2350,sale_cents:2350,stock:3}
);
let demo = {personal:0,version:0,orders:[], products:demoTeas, promotions:[
  {code:'TEA10',percent:10,minimum_cents:0,expires:new Date(Date.now()+30*86400000).toISOString().slice(0,10),active:true}
]};
try {
  const saved = JSON.parse(sessionStorage.getItem('tea-preview'));
  if (saved) {
    // Refresh sample descriptions and sizes without resetting stock or receipts.
    demo.orders = saved.orders;
    demo.personal = saved.personal ?? 0;
    demo.version = saved.version ?? 0;
    if (saved.promotions) demo.promotions = saved.promotions;
    for (const p of demo.products) {
      const old = saved.products.find(old => old.id === p.id);
      p.stock = old?.stock ?? p.stock;
      p.category = old?.category ?? p.category;
      p.listing = old?.listing;
      p.extra = old?.extra;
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
  const balance = {spent:0,points:0,personal:demo.personal};
  for (const order of demo.orders) {
    if (!order.lines || ['cancelled','refunded'].includes(order.status)) continue;
    balance.points -= order.redeemed || 0;
    if (order.status === 'completed') {
      const goods = order.total_cents-(order.shipping_cents || 0);
      balance.spent += goods;
      balance.points += Math.floor(goods/100);
    }
  }
  balance.points = Math.max(0,balance.points);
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
  const shipping = request.delivery === 'Demo delivery';
  if (request.checkout_version !== checkoutRules.version ||
      !(shipping ? checkoutRules.delivery : checkoutRules.pickup) ||
      !(request.payment === 'on_receipt' ? checkoutRules.on_receipt : checkoutRules.card))
    return Response.json({error:'checkout_changed'},{status:409});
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
  quote.shipping_cents = shipping ? deliveryFee(amount-quote.discount_cents) : 0;
  quote.total_cents += quote.shipping_cents;
  if (quote.redeemed !== (request.redeem || 0)) return Response.json({error:'invalid_points'},{status:422});
  if (request.expected_total_cents !== quote.total_cents) return Response.json({error:'price_changed'},{status:409});
  if (request.payment === 'decline') return Response.json({error:'payment_declined'},{status:422});
  let gross = 0, allocated = 0;
  const receipt = {id:demo.orders.length+1,...quote,promo:request.promo,request_id:request.request_id,
    payment:request.payment,delivery_days:shipping ? checkoutRules.days : 0,
    destination:shipping ? addresses.find(a => a.id === request.address_id)?.address || 'Sample address · 24 Jasmine Lane' : checkoutRules.address,
    status:'placed', created:new Date().toISOString(), delivery:request.delivery,
    lines:[...request.lines].sort((a,b) => a.id-b.id).map(line => {
      const p = updated.find(p => p.id === line.id);
      gross += line.quantity*sale(p);
      const next = Number(BigInt(gross)*BigInt(quote.discount_cents+quote.redeemed)/BigInt(amount));
      const savings = next-allocated;
      allocated = next;
      return {...line,name:itemName(p),cents:sale(p),savings};
    })};
  demo.products = updated;
  receipt.events = [paymentEvent(receipt,receipt.payment==='card'?'captured':'due','Demo member')];
  demo.orders.unshift(receipt);
  persistDemo();
  return Response.json(receipt);
}

const historyButton = $('#account');
historyButton.hidden = historyButton.disabled = false;
historyButton.textContent = 'Account';
historyButton.onclick = () => {
  $('#review').hidden = true;
  $('#receipt').hidden = true;
  const history = document.createElement('div');
  const head = element('div','','panel-head');
  const title = element('h2','Demo account');
  title.id = 'history-title';
  const dismiss = element('button','×','plain history-close');
  dismiss.setAttribute('aria-label','Close');
  dismiss.onclick = () => dialog.close();
  head.append(title,dismiss);
  const note = document.createElement('p');
  if (!demo.orders.length) note.textContent = 'No orders yet. Try checkout to see a receipt here.';
  note.setAttribute('role','status');
  const card = rewardCard(getRewards());
  const tabs = element('nav');
  tabs.id = 'tabs';
  tabs.setAttribute('aria-label','Account sections');
  const orders = element('div'), section = element('div');
  orders.append(note,card);
  history.append(head,element('small','Fictional data only · Saved in this tab'),tabs,orders,section);
  for (const label of ['Orders','Favorites','Reviews','Addresses']) {
    const tab = element('button',label);
    tab.setAttribute('aria-pressed',label === 'Orders');
    tab.onclick = () => {
      for (const other of tabs.children) other.setAttribute('aria-pressed',tab === other);
      orders.hidden = label !== 'Orders';
      section.hidden = !orders.hidden;
      if (orders.hidden) showCustomerSection(label.toLowerCase(),section);
    };
    tabs.append(tab);
  }
  for (const order of demo.orders) {
    const row = orderReceipt(order);
    orders.append(row);
    if (!order.lines) continue;
    const actions = element('div','','options');
    actions.append(buyAgain(order,dialog));
    if (order.status === 'placed') {
      const cancel = element('button','Cancel order','plain');
      cancel.onclick = async () => {
        if (order.status !== 'placed' || !confirmCancellation(order)) return;
        if (order.payment) paymentEvents(order).push(paymentEvent(order,order.payment==='card'?'refunded':'void','Demo member','cancelled'));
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
checkoutRules = {version:1,pickup:true,address:'10 Market Square',delivery:true,fee_cents:450,free_from_cents:3500,days:3,card:true,on_receipt:true};
let demoBrand = {name:'Tea House',headline:'Loose leaf tea',intro:'Single-origin teas and herbal blends. Choose your tin size.',accent:'red',currency:'USD',version:1};
let demoDocs = {privacy:{draft:'',published:'',version:1},terms:{draft:'',published:'',version:1}};
try {
  checkoutRules = JSON.parse(sessionStorage.getItem('tea-checkout')) || checkoutRules;
  demoBrand = JSON.parse(sessionStorage.getItem('tea-brand')) || demoBrand;
  demoDocs = JSON.parse(sessionStorage.getItem('tea-docs')) || demoDocs;
} catch {}
applyStorefront(demoBrand);
showPolicies({privacy:demoDocs.privacy.published,terms:demoDocs.terms.published});
restoreCart();
load().then(() => { message.textContent = ''; });

// Rebuild reports from the tab's receipts. Legacy text-only orders lack line data.
function demoSales(days) {
  const today = new Date().toISOString().slice(0,10);
  const start = new Date(Date.parse(today)-(days-1)*86400000).toISOString().slice(0,10);
  const daily = new Map(), sold = new Map(), pending = [];
  let cancelled = 0, refunded = 0, units = 0, shipping_cents = 0;
  for (const order of demo.orders) {
    const day = order.created?.slice(0,10);
    if (!day || day < start || day > today || !order.lines) continue;
    if (order.status === 'cancelled') { cancelled++; continue; }
    if (order.status === 'refunded') { refunded++; continue; }
    if (order.status !== 'completed') { pending.push(order); continue; }
    const entry = daily.get(day) || {day,orders:0,cents:0};
    shipping_cents += order.shipping_cents || 0;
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
  return {start,open:pending.length,cancelled,refunded,pending,units,shipping_cents,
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
  guardDocuments(panel,close);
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
      catch (e) {
        feedback.textContent = e.name==='QuotaExceededError' ? 'This tab is out of space. Try a smaller image.' : 'Could not load the demo. Please reload and try again.';
        feedback.scrollIntoView({block:'nearest'});
      }
    },
    notify:text => { feedback.textContent = text; },
    catalog:() => demo.products,
    saveListing:({id,category,listing,photos,remove}) => {
      const item = demo.products.find(p => p.id === id);
      const extra = photos.map((photo,i) => remove[i] ? null : photo ?
        'data:image/'+(photo.startsWith('iVBOR') ? 'png' : 'jpeg')+';base64,'+photo : item.extra?.[i]);
      const next = {...item,category,listing,extra};
      sessionStorage.setItem('tea-preview',JSON.stringify({...demo,products:demo.products.map(p => p===item ? next : p)}));
      Object.assign(item,next);
    },
    customers:({q,segment}) => {
      const username = 'Demo member';
      const orders = demo.orders.filter(o => o.lines && o.status === 'completed');
      const completed = orders.length;
      const row = {username,completed,spent:getRewards().spent,last_purchase:orders[0]?.created,
        personal:demo.personal,version:demo.version};
      const match = !segment || {new:!completed,once:completed===1,repeat:completed>=2,personal:demo.personal>0}[segment];
      return {total:1,buyers:Number(completed>0),repeat:Number(completed>=2),
        rows:match && username.toLowerCase().includes(q.toLowerCase()) ? [row] : []};
    },
    customerOrders:(_,before) => demo.orders.filter(o => o.lines && (!before || o.id<before)).slice(0,20),
    saveCustomer:({personal}) => {
      const next = {personal,version:demo.version+1};
      sessionStorage.setItem('tea-preview',JSON.stringify({...demo,...next}));
      Object.assign(demo,next);
      return next;
    },
    checkout:() => checkoutRules,
    saveCheckout:data => {
      const next = {...data,version:data.version+1};
      sessionStorage.setItem('tea-checkout',JSON.stringify(next));
      return next;
    },
    settings:() => demoBrand,
    saveStore:data => {
      const next = {...data,version:data.version+1};
      sessionStorage.setItem('tea-brand',JSON.stringify(next));
      return demoBrand = next;
    },
    documents:() => structuredClone(demoDocs),
    editDocument:({kind,text,action}) => {
      const next = {...demoDocs[kind],version:demoDocs[kind].version+1};
      if (action==='save') next.draft = text;
      else {
        next.published = action==='publish' ? next.draft : '';
        next.published_at = new Date().toISOString();
      }
      sessionStorage.setItem('tea-docs',JSON.stringify({...demoDocs,[kind]:next}));
      return demoDocs[kind] = next;
    },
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
    payments:demoPayments,
    refund:demoRefund,
    sales:demoSales,
    advance:order => {
      if (order.status==='processing' && order.payment==='on_receipt') {
        paymentEvents(order).push(paymentEvent(order,'captured','Demo manager'));
      }
      order.status = order.status === 'placed' ? 'processing' : 'completed';
      persistDemo();
    }
  };
  await source.run(async () => {
    const ops = await import(base + '/operations.js?v=payments-13');
    for (const [label,display] of [['Inventory',ops.inventory],['Catalog',ops.catalog],['Sales',ops.sales],['Payments',ops.payments],['Promotions',ops.promotions],['Storefront',ops.storefront],['Checkout',ops.checkout],['Documents',ops.documents],['Customers',ops.customers]]) {
      const tab = element('button',label,'plain');
      tab.onclick = () => source.run(async () => {
        if (!canLeaveDocuments(panel)) return;
        for (const other of tabs.children) other.setAttribute('aria-pressed',tab === other);
        content.scrollTop = 0;
        await display(content,source);
      });
      tabs.append(tab);
    }
    tabs.firstChild.click();
  });
};

function paymentEvent(order,kind,actor,reason='') {
  return {kind,actor,reason,created:new Date().toISOString(),amount_cents:order.total_cents};
}

// Import receipts saved by previous versions of the walkthrough in this tab.
function paymentEvents(order) {
  if (!order.events) {
    const card = order.payment==='card';
    const imported = (kind,created,reason='') => ({kind,created,reason,amount_cents:order.total_cents});
    order.events = [imported(card?'captured':'due',order.created)];
    if (order.status==='cancelled') order.events.push(imported(card?'refunded':'void',null,'cancelled'));
    if (order.status==='completed' && !card) order.events.push(imported('captured',null));
  }
  return order.events;
}

function demoPayments(before) {
  const report = {captured_cents:0,refunded_cents:0,due_cents:0,orders:[],more:false};
  for (const order of demo.orders) {
    if (!['card','on_receipt'].includes(order.payment)) continue;
    const events = paymentEvents(order);
    for (const e of events) {
      if (e.kind==='captured') report.captured_cents += e.amount_cents;
      if (e.kind==='refunded') report.refunded_cents += e.amount_cents;
    }
    if (events.at(-1).kind==='due') report.due_cents += order.total_cents;
    if (!before || order.id<before) {
      if (report.orders.length<20) report.orders.push(order);
      else report.more = true;
    }
  }
  report.net_cents = report.captured_cents-report.refunded_cents;
  return report;
}

function demoRefund({id,expected_total_cents,reason}) {
  const order = demo.orders.find(o => o.id===id);
  if (!order || order.total_cents!==expected_total_cents || !['returned','duplicate','service'].includes(reason)) throw Error('invalid_refund');
  const events = paymentEvents(order);
  const last = events.at(-1);
  if (order.status==='refunded' && last.reason===reason) return;
  if (order.status!=='completed' || last.kind!=='captured') throw Error('payment_changed');
  const next = {...order,status:'refunded',events:[...events,paymentEvent(order,'refunded','Demo manager',reason)]};
  sessionStorage.setItem('tea-preview',JSON.stringify({...demo,orders:demo.orders.map(o => o===order ? next : o)}));
  Object.assign(order,next);
}
