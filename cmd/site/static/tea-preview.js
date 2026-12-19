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
let demo = {orders:[], products:demoTeas};
try {
  const saved = JSON.parse(sessionStorage.getItem('tea-preview'));
  if (saved) {
    // Refresh sample descriptions and sizes without resetting stock or receipts.
    demo.orders = saved.orders;
    for (const p of demo.products) p.stock = saved.products.find(old => old.id === p.id)?.stock ?? p.stock;
  }
} catch {}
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
    status:'placed', created:new Date().toISOString(), delivery:request.delivery,
    lines:request.lines.map(line => {
      const p = updated.find(p => p.id === line.id);
      return {...line,name:itemName(p),cents:sale(p)};
    })};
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
  history.append(head,note);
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
          demo.products.find(p => p.id === line.id).stock += line.quantity;
        }
        try { sessionStorage.setItem('tea-preview',JSON.stringify(demo)); } catch {}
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
