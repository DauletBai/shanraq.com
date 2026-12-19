// The public walkthrough is a tab-local simulation. It never posts to the site.
function cartStorage() { return sessionStorage; }
const demoTeas = [
  {id:1,name:'Morning Assam',origin:'India · Black tea',cents:1200,stock:12,description:'A bold, malty black tea. Steep for 4 minutes at 95°C.'},
  {id:2,name:'Jasmine Mist',origin:'China · Green tea',cents:1450,stock:8,description:'Delicate green tea scented with jasmine. Steep for 2 minutes at 80°C.'},
  {id:3,name:'Amber Rooibos',origin:'South Africa · Herbal',cents:1050,stock:5,description:'Naturally caffeine-free with a honeyed finish. Steep for 5 minutes at 100°C.'}
];
demoTeas.forEach((p,i) => Object.assign(p,{category:['Black tea','Green tea','Herbal'][i],variant:'100 g',sale_cents:p.cents}));
const large = {...demoTeas[0],id:4,parent_id:1,variant:'250 g',cents:2700,sale_cents:2430,discount:10,stock:4};
demoTeas.push(large);
let demo = {orders:[], products:demoTeas};
try { demo = JSON.parse(sessionStorage.getItem('tea-preview')) || demo; } catch {}
// Upgrade open demo tabs once, keeping their existing stock and receipts.
if (demo.products.some(p => !p.category) || !demo.products.some(p => p.id === large.id)) {
  demo.products = demoTeas.map(p => ({...p,stock:demo.products.find(old => old.id === p.id)?.stock ?? p.stock}));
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
    p.stock -= line.quantity;
  }
  if (request.expected_total_cents !== amount) return Response.json({error:'price_changed'},{status:409});
  const receipt = {id:demo.orders.length+1,total_cents:amount,request_id:request.request_id,
    items:request.lines.map(l => l.quantity + ' × ' + itemName(updated.find(p => p.id === l.id))).join(', ')};
  demo.products = updated;
  demo.orders.unshift(receipt);
  try { sessionStorage.setItem('tea-preview',JSON.stringify(demo)); } catch {}
  return Response.json(receipt);
}

const historyButton = $('#account');
historyButton.hidden = historyButton.disabled = false;
historyButton.textContent = 'Orders';
historyButton.onclick = () => {
  $('#review').hidden = true;
  $('#receipt').hidden = true;
  const history = document.createElement('div');
  const title = document.createElement('h2');
  title.id = 'history-title';
  title.textContent = 'Demo orders';
  const note = document.createElement('p');
  note.textContent = demo.orders.length ? 'Visible only in this tab.' : 'No orders yet. Try checkout to see a receipt here.';
  history.append(title,note);
  for (const order of demo.orders) {
    const row = document.createElement('div');
    row.className = 'record';
    row.textContent = '#' + order.id + ' · ' + order.items + ' · ' + usd(order.total_cents);
    history.append(row);
  }
  const close = document.createElement('button');
  close.textContent = 'Continue shopping';
  close.onclick = () => dialog.close();
  history.append(close);
  dialog.append(history);
  dialog.setAttribute('aria-labelledby',title.id);
  dialog.removeAttribute('aria-describedby');
  dialog.addEventListener('close',() => history.remove(),{once:true});
  dialog.showModal();
};
restoreCart();
load().then(() => { message.textContent = ''; });
