const $ = selector => document.querySelector(selector);
const header = $('header');
function syncHeader() {
  header.classList.toggle('scrolled', window.scrollY > 0);
}
window.addEventListener('scroll', syncHeader, {passive:true});
window.addEventListener('pageshow', syncHeader);
syncHeader();

let yearTimer;
function syncYear() {
  clearTimeout(yearTimer);
  const now = new Date();
  $('#year').textContent = now.getFullYear();
  const nextYear = new Date(now.getFullYear() + 1, 0, 1);
  // Browser timers have a signed 32-bit delay limit. Resync at least daily.
  yearTimer = setTimeout(syncYear, Math.min(nextYear - now, 86400000));
}
syncYear();
window.addEventListener('pageshow', syncYear);
document.addEventListener('visibilitychange', () => { if (!document.hidden) syncYear(); });

const system = matchMedia('(prefers-color-scheme: dark)');
let preference;
try { preference = localStorage.getItem('tea-theme'); } catch {}
function applyTheme() {
  const dark = preference ? preference === 'dark' : system.matches;
  document.documentElement.dataset.theme = dark ? 'dark' : 'light';
  const label = dark ? 'Switch to light theme' : 'Switch to dark theme';
  $('#theme').setAttribute('aria-label', label);
  $('#theme').title = label;
}
$('#theme').onclick = () => {
  preference = document.documentElement.dataset.theme === 'dark' ? 'light' : 'dark';
  try { localStorage.setItem('tea-theme', preference); } catch {}
  applyTheme();
};
system.onchange = applyTheme;
applyTheme();

const money = cents => '$' + (cents / 100).toFixed(2);
const cart = new Map();
const message = $('#message');
const checkout = $('#checkout');
const dialog = $('dialog'), review = $('#review'), notice = $('#notice');
let products = [], pending, busy = false, user = null, total = 0;
const base = document.body.dataset.base || '';
const detail = Number(location.pathname.match(/\/products\/(\d+)$/)?.[1] || 0);
const cartKey = () => 'tea-cart:' + (user?.username || '');
function saveCart() {
  try { cartStorage().setItem(cartKey(), JSON.stringify({items:[...cart], pending})); } catch {}
}

function restoreCart() {
  cart.clear();
  pending = null;
  try {
    const saved = JSON.parse(cartStorage().getItem(cartKey()));
    if (!Array.isArray(saved?.items)) return;
    for (const [id,q] of saved.items) {
      if (Number.isInteger(id) && Number.isInteger(q) && q > 0 && q <= 20) cart.set(id,q);
    }
    if (saved.pending?.request_id && Array.isArray(saved.pending.lines) && Array.isArray(saved.pending.snapshot)) {
      pending = saved.pending;
    }
  } catch {}
}

function filtered() {
  if (detail) return products.filter(p => p.id === detail);
  const text = $('#search').value.toLowerCase().trim();
  const availability = $('#availability').value;
  const list = products.filter(p =>
    (availability === 'all' || (availability === 'stock') === (p.stock > 0)) &&
    (p.name + ' ' + p.origin + ' ' + p.description).toLowerCase().includes(text));
  const order = $('#sort').value;
  if (order === 'name') list.sort((a,b) => a.name.localeCompare(b.name));
  if (order === 'asc' || order === 'desc') list.sort((a,b) => (a.cents-b.cents)*(order === 'asc' ? 1 : -1));
  return list;
}

for (const input of document.querySelectorAll('#filters>*')) input.oninput = render;
$('#reset').onclick = () => {
  $('#search').value = '';
  $('#availability').value = 'all';
  $('#sort').value = 'id';
  render();
};

function cartProducts() {
  return pending?.snapshot || products.filter(p => cart.has(p.id));
}

function change(p, delta) {
  const count = (cart.get(p.id) || 0) + delta;
  if (count) cart.set(p.id,count);
  else cart.delete(p.id);
  saveCart();
  message.textContent = '';
  render();
}

function render() {
  const focus = document.activeElement.dataset.key;
  const shelf = $('#shelf'), basket = $('#cart');
  shelf.replaceChildren();
  basket.replaceChildren();
  total = 0;
  const list = filtered();
  $('#empty').hidden = !!list.length || !!detail;
  if (detail) {
    $('main').classList.add('detail');
    $('#all').hidden = false;
    $('#filters').hidden = true;
    $('h1').textContent = list[0]?.name || 'This tea is unavailable';
    document.title = $('h1').textContent + ' · Tea House';
    $('#intro').textContent = list.length ? list[0].origin + ' · 100 g' : 'Choose another tea from the catalog.';
  }
  for (const p of list) {
    const q = cart.get(p.id) || 0;
    const limit = Math.min(20, p.stock);
    const card = $('template').content.cloneNode(true);
    card.querySelector('article').className = ['amber','','green'][p.id % 3];
    const link = card.querySelector('a');
    card.querySelector('.tin strong').textContent = link.textContent = p.name;
    link.href = base + '/products/' + p.id;
    if (detail) {
      card.querySelector('p').hidden = false;
      card.querySelector('p').textContent = p.description;
      card.querySelector('h2').textContent = p.stock ? p.stock + ' in stock' : 'Sold out';
    }
    card.querySelector('.info small').textContent = detail ? 'Availability' : p.origin;
    card.querySelector('.info strong').textContent = money(p.cents);
    const add = card.querySelector('button');
    add.textContent = !p.stock ? 'Sold out' : q >= limit ? 'Limit reached' : q ? 'Add one' : 'Add to cart';
    add.dataset.key = 'add' + p.id;
    add.setAttribute('aria-label', add.textContent + ' · ' + p.name);
    add.disabled = busy || !!pending || q >= limit || (!q && cart.size >= 20);
    add.onclick = () => change(p, 1);
    shelf.append(card);
  }
  for (const p of cartProducts()) {
    const limit = Math.min(20,p.stock);
    const q = cart.get(p.id);
    if (!q) continue;
    total += q * p.cents;
    const row = document.createElement('div');
    row.className = 'line';
    const title = document.createElement('div');
    title.textContent = p.name;
    const price = document.createElement('small');
    price.textContent = money(q * p.cents);
    title.append(price);
    const qty = document.createElement('div');
    qty.className = 'qty';
    for (const delta of [-1, 1]) {
      const button = document.createElement('button');
      button.textContent = delta < 0 ? '−' : '+';
      button.dataset.key = (delta < 0 ? 'less' : 'more') + p.id;
      button.setAttribute('aria-label', (delta < 0 ? 'Remove one ' : 'Add one ') + p.name);
      button.disabled = !!pending || (delta > 0 && q >= limit);
      button.onclick = () => change(p, delta);
      qty.append(button);
      if (delta < 0) qty.append(String(q));
    }
    row.append(title, qty);
    basket.append(row);
  }
  $('#total').textContent = money(total);
  checkout.disabled = busy || !total;
  checkout.textContent = busy ? 'Placing order…' : pending ? 'Retry same order' : 'Place demo order';
  $('#confirm').disabled = busy;
  $('#confirm').textContent = busy ? 'Placing order…' : pending ? 'Retry same order' : 'Confirm demo order';
  $('#back').disabled = busy;
  $('#back').textContent = pending ? 'Close' : 'Back to cart';
  $('fieldset').disabled = !!pending;
  if (focus) document.querySelector('[data-key="' + focus + '"]')?.focus({preventScroll:true});
}

async function load() {
  products = await getCatalog();
  if (!pending) {
    for (const [id,q] of cart) {
      const stock = products.find(p => p.id === id)?.stock;
      if (!stock) cart.delete(id);
      else if (q > stock) cart.set(id,stock);
    }
    saveCart();
  }
  render();
}

function destination() {
  $('#destination').textContent = review.elements.delivery.value === 'Store pickup'
    ? 'Tea House · 10 Market Square' : 'Sample address · 24 Jasmine Lane';
}
review.onchange = destination;
checkout.onclick = () => {
  if (!pending) {
    review.reset();
    notice.textContent = '';
  }
  if (pending) review.elements.delivery.value = pending.delivery;
  $('#review-note').textContent = (user ? 'Ordering as ' + user.username : 'Guest checkout') + ' · No real payment or shipping.';
  destination();
  const summary = $('#summary');
  summary.replaceChildren();
  for (const p of cartProducts()) {
    const q = cart.get(p.id);
    if (!q) continue;
    const row = document.createElement('div');
    row.className = 'line';
    const price = document.createElement('strong');
    price.textContent = money(p.cents * q);
    row.append(q + ' × ' + p.name, price);
    summary.append(row);
  }
  $('#due').textContent = $('#total').textContent;
  review.hidden = false;
  $('#receipt').hidden = true;
  dialog.setAttribute('aria-labelledby', 'order-title');
  dialog.removeAttribute('aria-describedby');
  dialog.showModal();
  dialog.scrollTop = 0;
};
$('#back').onclick = $('#done').onclick = () => dialog.close();
dialog.oncancel = event => { if (busy) event.preventDefault(); };
dialog.onclose = () => {
  if (checkout.disabled) $('#shelf button:enabled')?.focus({preventScroll:true});
};

review.onsubmit = async event => {
  event.preventDefault();
  if (busy) return;
  pending ??= {request_id: crypto.randomUUID(), delivery:review.elements.delivery.value,
    expected_total_cents:total, snapshot:cartProducts(), lines: [...cart].filter(([,q]) => q > 0).map(([id,quantity]) => ({id,quantity}))};
  saveCart();
  busy = true;
  message.textContent = notice.textContent = '';
  render();
  try {
    const {snapshot,...order} = pending;
    const res = await submitOrder(order);
    const data = await res.json();
    if (res.ok) {
      message.textContent = 'Order #' + data.id + ' confirmed · ' + money(data.total_cents);
      $('#result').textContent = 'Order #' + data.id + ' · ' + money(data.total_cents) + ' · ' + review.elements.delivery.value;
      review.hidden = true;
      $('#receipt').hidden = false;
      dialog.setAttribute('aria-labelledby', 'receipt-title');
      dialog.setAttribute('aria-describedby', 'result');
      $('#done').focus();
    } else if (res.status === 401 || res.status === 403) {
      dialog.close();
      location.reload();
      return;
    } else if (res.status === 409 || res.status === 422) {
      message.textContent = data.error === 'price_changed' ? 'Prices changed. Review your cart before confirming.' :
        data.error === 'stock_unavailable' ? 'Stock changed. Please review your cart.' : 'Order changed. Please check your order history.';
      pending = null;
      saveCart();
      dialog.close();
      await load().catch(() => { message.textContent += ' Reload to update the catalog.'; });
      return;
    } else throw Error();
    pending = null;
    cart.clear();
    saveCart();
    await load().catch(() => { message.textContent += ' Reload to update stock.'; });
  } catch {
    message.textContent = notice.textContent = 'Could not confirm the order. Retry safely with the same cart.';
  } finally {
    busy = false;
    render();
  }
};
