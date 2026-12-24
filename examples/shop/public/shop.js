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

const usd = cents => '$' + (cents / 100).toFixed(2);
const rates = new Map([['USD',100],['EUR',90],['GBP',78],['KZT',50000]]);
let currency = 'USD', currencyFormat, storeName = 'Tea House';
const money = (cents, quantity=1) => currency === 'USD' ? usd(cents * quantity)
  : currencyFormat.format(Math.round(cents * rates.get(currency) / 100) * quantity / 100);
const itemName = p => p.variant ? p.name + ' · ' + p.variant : p.name;
const sale = p => p.sale_cents ?? p.cents;
const family = p => p.parent_id || p.id;
const choices = new Map();
function setCurrency(code) {
  currency = rates.has(code) ? code : 'USD';
  currencyFormat = new Intl.NumberFormat('en-US',{style:'currency',currency});
  $('#currency').value = currency;
  $('#rates').hidden = currency === 'USD';
  $('#rates').textContent = 'Demo rate · 1 USD = ' + money(100) + '. Orders are recorded in USD.';
}
function displayCurrency(fallback) {
  try { fallback = sessionStorage.getItem('tea-currency') || fallback; } catch {}
  setCurrency(fallback);
}
displayCurrency('USD');
$('#currency').onchange = event => {
  setCurrency(event.target.value);
  try { sessionStorage.setItem('tea-currency', currency); } catch {}
  render();
};
function applyStorefront(settings) {
  if ('policies' in settings) showPolicies(settings.policies);
  storeName = settings.name;
  $('#store-name').textContent = $('#footer-name').textContent = storeName;
  const custom = !!settings.logo || storeName !== 'Tea House';
  $('.brand').setAttribute('aria-label',storeName);
  $('.brand span').hidden = $('#framework-name').hidden = custom;
  const mark = settings.logo ? 'data:image/png;base64,' + settings.logo : '';
  for (const [picture,fallback] of [[$('.brand picture'),'shanraq.svg'],[$('template').content.querySelector('picture'),'shanraq-light.svg']]) {
    picture.querySelector('img').src = mark || '/assets/brand/' + fallback;
    picture.querySelector('source').srcset = mark || '/assets/brand/readme-pulse-still.svg';
    picture.classList.toggle('custom-mark',!!mark);
  }
  $('link[rel=icon]').href = settings.icon ? 'data:image/png;base64,' + settings.icon : '/assets/brand/shanraq.svg';
  document.documentElement.dataset.accent = settings.accent;
  if (!detail) {
    document.title = custom ? storeName : storeName + ' · Shanraq';
    const dot = document.createElement('span');
    dot.textContent = '.';
    $('h1').replaceChildren(settings.headline, dot);
    $('#intro').textContent = settings.intro;
  }
  displayCurrency(settings.currency);
}
const cart = new Map();
const message = $('#message');
const checkout = $('#checkout');
const dialog = $('dialog'), review = $('#review'), notice = $('#notice');
let products = [], pending, busy = false, user = null, total = 0;
const base = document.body.dataset.base || '';
const detail = Number(location.pathname.match(/\/products\/(\d+)(?:-[a-z0-9-]+)?$/)?.[1] || 0);
function productURL(p) {
  const slug = p.listing?.slug || (p.name+' '+p.variant).toLowerCase().replace(/[^a-z0-9]+/g,'-')
    .replace(/^-/, '').slice(0,64).replace(/-$/, '') || 'product';
  return base+'/products/'+p.id+'-'+slug;
}
function filtered() {
  const text = $('#search').value.toLowerCase().trim();
  const availability = $('#availability').value;
  const [category,sub] = JSON.parse($('#category').value || '[]');
  const current = products.find(p => p.id === detail);
  if (detail && !current) return [];
  const groups = new Map();
  for (const p of products) {
    if (!detail && favoritesOnly && !favorites.has(family(p))) continue;
    if (detail ? family(p) !== family(current) :
        (category && p.category !== category) || (sub && p.listing?.subcategory !== sub) ||
        (availability !== 'all' && (availability === 'stock') !== (p.stock > 0)) ||
        ![p.name,p.origin,p.description,p.category,p.variant,p.listing?.subcategory,...(p.listing?.attributes || []).map(a=>a.name+' '+a.value)].join(' ').toLowerCase().includes(text)) continue;
    if (!groups.has(family(p))) groups.set(family(p),[]);
    groups.get(family(p)).push(p);
  }
  const list = [];
  for (const [key,options] of groups) {
    const chosen = current || options.find(p => p.id === choices.get(key)) || options.find(p => p.stock) || options[0];
    list.push({...chosen,options});
  }
  const order = $('#sort').value;
  if (order === 'name') list.sort((a,b) => a.name.localeCompare(b.name));
  if (order === 'asc' || order === 'desc') list.sort((a,b) => (sale(a)-sale(b))*(order === 'asc' ? 1 : -1));
  return list;
}

for (const input of document.querySelectorAll('#filters>*')) input.oninput = render;
$('#reset').onclick = () => {
  favoritesOnly = false;
  $('#search').value = $('#category').value = '';
  choices.clear();
  $('#availability').value = 'all';
  $('#sort').value = 'id';
  render();
};

function element(tag, text, className='') {
  const node = document.createElement(tag);
  node.className = className;
  node.textContent = text;
  return node;
}
// Receipts keep the USD amounts paid, even if the catalog or currency changes.
function paymentSummary(order) {
  if (!order.payment) return '';
  const later = order.payment === 'on_receipt';
  const status = order.payment_status || (order.status === 'refunded' ? 'refunded' : order.status === 'cancelled' ? (later ? 'void' : 'refunded') :
    later && order.status !== 'completed' ? 'due' : 'paid');
  return (later ? 'Pay on receipt' : 'Demo card') + ' · ' + status + ' (simulation)';
}

function orderReceipt(order) {
  const row = element('div','','record');
  const head = element('div','','record-head');
  head.append(element('strong','Order #' + order.id),element('strong',usd(order.total_cents)));
  row.append(head);
  if (!order.lines) {
    row.append(element('div',order.items)); // Earlier preview receipts were text only.
    return row;
  }
  const date = new Date(order.created).toLocaleString('en-US',{dateStyle:'medium',timeStyle:'short'});
  row.append(element('small',date + ' · ' + order.delivery));
  if (order.destination) row.append(element('small',order.destination));
  if (order.payment) row.append(element('small',paymentSummary(order)));
  if (order.status==='refunded') row.append(element('small','Full simulated refund · '+usd(order.total_cents)+' including any shipping.'));
  if (order.delivery_days) row.append(element('small','Delivery · '+usd(order.shipping_cents)+' · '+deliveryTime(order.delivery_days)));
  const status = element('span',order.status,'order-status');
  status.dataset.status = order.status;
  head.firstChild.append(status);
  for (const item of order.lines) {
    const line = element('div','','receipt-line');
    const name = element('span',item.name);
    name.append(element('small',item.quantity + ' × ' + usd(item.cents)));
    line.append(name,element('span',usd(item.quantity * item.cents)));
    row.append(line);
  }
  if (order.discount_cents) row.append(element('small','Discount · '+order.percent+'%  −'+usd(order.discount_cents)));
  if (order.redeemed) row.append(element('small','Points  −'+usd(order.redeemed)+(['cancelled','refunded'].includes(order.status) ? ' · returned' : '')));
  return row;
}

function confirmCancellation(order) {
  return confirm('Cancel order #' + order.id + ' and return its items to stock?');
}

function buyAgain(order, modal) {
  const add = element('button','Buy again');
  add.disabled = cartLocked();
  add.onclick = async () => {
    if (cartLocked()) return;
    add.disabled = true;
    modal.querySelector('.reorder-note')?.remove();
    const warn = text => {
      const warning = element('p',text,'reorder-note');
      warning.setAttribute('role','alert');
      add.parentElement.after(warning);
      warning.scrollIntoView({block:'nearest'});
    };
    try {
      const latest = await getCatalog();
      if (modal.open && add.isConnected && !cartLocked()) await reorder(order,modal,latest,warn);
    } catch {
      warn('Could not check the catalog. Please try again.');
    } finally {
      add.disabled = false;
    }
  };
  return add;
}

async function reorder(order, modal, latest, warn) {
  // Check every SKU before updating the cart. Never substitute another size.
  const next = new Map(cart);
  let changed = false;
  for (const item of order.lines) {
    const product = latest.find(p => p.id === item.id);
    const quantity = (next.get(item.id) || 0) + item.quantity;
    if (!product || quantity > Math.min(20,product.stock) || (!next.has(item.id) && next.size >= 20)) {
      const reason = !product || quantity > product.stock ? 'Unavailable in this quantity' : 'Cart limit reached';
      return warn(reason + ' · ' + item.name + '. Your cart is unchanged.');
    }
    if (sale(product) !== item.cents || itemName(product) !== item.name) changed = true;
    next.set(item.id,quantity);
  }
  for (const [id,quantity] of cart) {
    const product = latest.find(p => p.id === id);
    if (!product || quantity > product.stock) return warn('Stock changed in your cart. Reload to review it before adding more.');
  }
  products = latest;
  if (!await updateCart(next)) return warn(cartHint);
  modal.close();
  message.textContent = 'Added items from order #' + order.id + '. ' +
    (changed ? 'Some details or prices changed. Review your cart.' : 'Review your cart before checkout.');
  checkout.focus();
  message.scrollIntoView({block:'nearest'});
}

function cartProducts() {
  return pending?.snapshot || products.filter(p => cart.has(p.id));
}

function render() {
  const focus = document.activeElement.dataset.key;
  const shelf = $('#shelf'), basket = $('#cart');
  shelf.replaceChildren();
  basket.replaceChildren();
  total = 0;
  let converted = 0;
  const list = filtered();
  showFavoriteCount();
  $('#empty').hidden = !!list.length || !!detail;
  if (detail) {
    $('main').classList.add('detail');
    $('#all').hidden = false;
    $('#filters').hidden = true;
    $('h1').textContent = list[0]?.name || 'This product is unavailable';
    document.title = list[0]?.listing?.title || (list.length ? itemName(list[0]) : $('h1').textContent) + ' · ' + storeName;
    $('#intro').textContent = list.length ? list[0].origin + ' · ' + list[0].variant : 'Choose another product from the catalog.';
  }
  for (const p of list) {
    const q = cart.get(p.id) || 0;
    const limit = Math.min(20, p.stock);
    const card = $('template').content.cloneNode(true);
    card.querySelector('article').className = ['amber','','green'][family(p) % 3];
    const link = card.querySelector('a');
    card.querySelector('.tin strong').textContent = link.textContent = p.name;
    card.querySelector('.tin small').textContent = storeName.toUpperCase();
    const display = card.querySelector('.display');
    decorateProduct(card,p);
    if (p.discount) {
      const tag = document.createElement('span');
      tag.className = 'deal';
      tag.textContent = '−' + p.discount + '%';
      display.append(tag);
    }
    link.href = productURL(p);
    if (detail) {
      card.querySelector('p').hidden = false;
      const description = card.querySelector('p');
      description.textContent = p.description;
      const specs = element('dl','','specs');
      specs.append(element('dt','Category'),element('dd',[p.category,p.listing?.subcategory].filter(Boolean).join(' / ')));
      for (const a of p.listing?.attributes || []) specs.append(element('dt',a.name),element('dd',a.value));
      description.after(specs);
      card.querySelector('h2').textContent = p.stock ? p.stock + ' in stock' : 'Sold out';
    }
    card.querySelector('.info small').textContent = detail ? 'Availability' : p.origin;
    const select = card.querySelector('.variants');
    select.hidden = false;
    select.setAttribute('aria-label','Variant of ' + p.name);
    select.dataset.key = 'variant' + family(p);
    for (const sku of p.options) select.add(new Option(sku.variant + (!sku.stock ? ' · Sold out' : sku.discount ? ' · −' + sku.discount + '%' : ''),sku.id));
    select.value = p.id;
    if (p.options.length === 1) {
      const label = document.createElement('small');
      label.className = 'single';
      label.textContent = p.variant;
      select.replaceWith(label);
    } else select.onchange = () => {
      if (detail) location.assign(productURL(p.options.find(sku=>sku.id===Number(select.value))));
      else {
        choices.set(family(p),Number(select.value));
        render();
      }
    };
    const amount = card.querySelector('.info strong');
    amount.textContent = money(sale(p));
    if (p.discount) {
      const old = document.createElement('del');
      old.textContent = money(p.cents);
      amount.prepend(old);
    }
    const add = card.querySelector('.info div button');
    add.textContent = !p.stock ? 'Sold out' : q >= limit ? 'Limit reached' : q ? 'Add one' : 'Add to cart';
    add.dataset.key = 'add' + p.id;
    add.setAttribute('aria-label', add.textContent + ' · ' + itemName(p));
    add.disabled = cartLocked() || q >= limit || (!q && cart.size >= 20);
    add.onclick = () => change(p, 1);
    shelf.append(card);
  }
  for (const p of cartProducts()) {
    const limit = Math.min(20,p.stock);
    const q = cart.get(p.id);
    if (!q) continue;
    total += q * sale(p);
    converted += q * Math.round(sale(p) * rates.get(currency) / 100);
    const row = document.createElement('div');
    row.className = 'line';
    const title = document.createElement('div');
    title.textContent = itemName(p);
    const price = document.createElement('small');
    price.textContent = money(sale(p),q);
    title.append(price);
    if (!pending && (user || base)) title.append(laterButton(p));
    const qty = document.createElement('div');
    qty.className = 'qty';
    for (const delta of [-1, 1]) {
      const button = document.createElement('button');
      button.textContent = delta < 0 ? '−' : '+';
      button.dataset.key = (delta < 0 ? 'less' : 'more') + p.id;
      button.setAttribute('aria-label', (delta < 0 ? 'Remove one ' : 'Add one ') + itemName(p));
      button.disabled = cartLocked() || (delta > 0 && q >= limit);
      button.onclick = () => change(p, delta);
      qty.append(button);
      if (delta < 0) qty.append(String(q));
    }
    row.append(title, qty);
    basket.append(row);
  }
  $('#total').textContent = currency === 'USD' ? usd(total) : currencyFormat.format(converted / 100);
  cartControls();
  checkout.disabled = busy || !total || cartSaving || cartBlocked;
  checkout.textContent = busy ? 'Placing order…' : pending ? 'Retry same order' : 'Place demo order';
  $('#confirm').disabled = busy || checking;
  $('#confirm').textContent = busy ? 'Placing order…' : pending ? 'Retry same order' : 'Confirm demo order';
  $('#back').disabled = busy;
  $('#back').textContent = pending ? 'Close' : 'Back to cart';
  review.querySelector('fieldset').disabled = !!pending;
  $('#pay-method').disabled = !!pending;
  $('#delivery-address').disabled = !!pending || $('#delivery-address').hidden;
  if (focus) document.querySelector('[data-key="' + focus + '"]')?.focus({preventScroll:true});
}

async function load() {
  products = await getCatalog();
  const category = $('#category'), prior = category.value;
  const tree = new Map();
  for (const p of products) {
    if (!tree.has(p.category)) tree.set(p.category,new Set());
    if (p.listing?.subcategory) tree.get(p.category).add(p.listing.subcategory);
  }
  category.replaceChildren(new Option('All categories',''));
  for (const name of [...tree.keys()].sort()) {
    category.add(new Option(name,JSON.stringify([name])));
    for (const sub of [...tree.get(name)].sort()) category.add(new Option(name+' / '+sub,JSON.stringify([name,sub])));
  }
  if ([...category.options].some(o=>o.value===prior)) category.value = prior;
  if (!pending && !cartBlocked && !cartSaving) await reconcileCart();
  render();
}

function tierRate(balance) {
  return balance?.spent >= 25000 ? 10 : balance?.spent >= 10000 ? 5 : 0;
}

function memberRate(balance) {
  return Math.max(tierRate(balance),balance?.personal || 0);
}

function rewardCard(balance) {
  const card = element('div','','rewards-card');
  const rate = memberRate(balance);
  card.append(element('strong',balance.points+' points · '+usd(balance.points)),
    element('small',usd(balance.spent)+' in completed purchases before shipping'+(rate ? ' · '+rate+'% off' : '')),
    element('small','Earn 1 point per full dollar on goods. Save 5% after $100 and 10% after $250. The highest of your tier, personal and promo discounts applies.'));
  if (balance.personal) card.append(element('small','Personal discount · '+balance.personal+'%'));
  return card;
}

function offerPrice(subtotal, member, offer, spend) {
  const percent = Math.max(memberRate(member),offer?.percent || 0);
  const discount_cents = Math.floor(subtotal * percent / 100);
  const limit = Math.min(member?.points || 0,subtotal-discount_cents-1);
  const redeemed = spend ? limit : 0;
  return {percent,discount_cents,limit,redeemed,total_cents:subtotal-discount_cents-redeemed};
}

const promo = $('#promo'), applyCode = $('#apply-code'), spend = $('#spend');
let member, offer, pricing, checking = false, reviewID = 0;
let checkoutRules;
function deliveryFee(discounted) {
  const {fee_cents,free_from_cents} = checkoutRules;
  return free_from_cents && discounted >= free_from_cents ? 0 : fee_cents;
}
function deliveryTime(days) {
  return 'Estimated '+days+(days === 1 ? ' day' : ' days');
}
function configureCheckout() {
  const {pickup,delivery,card,on_receipt} = checkoutRules;
  const methods = review.elements.delivery;
  methods[0].parentElement.hidden = pending ? pending.delivery !== methods[0].value : !pickup;
  methods[1].parentElement.hidden = pending ? pending.delivery !== methods[1].value : !delivery;
  methods.value = pending?.delivery || (pickup ? methods[0].value : methods[1].value);
  const pay = $('#pay-method');
  pay.replaceChildren();
  if (pending && !pending.payment) pay.add(new Option('Original order','legacy'));
  if (pending ? pending.payment === 'card' : card) pay.add(new Option('Demo card · Approved','card'));
  if (pending ? pending.payment === 'on_receipt' : on_receipt) pay.add(new Option('Pay on receipt','on_receipt'));
  if (card && !pending) pay.add(new Option('Demo card · Declined','decline'));
}

function showPrice() {
  const delivery = review.elements.delivery.value === 'Demo delivery';
  pricing = pending?.pricing || offerPrice(total,member,offer,spend.checked);
  const fee = pending ? pricing.shipping_cents || 0 : deliveryFee(total-pricing.discount_cents);
  if (!pending) {
    pricing.shipping_cents = delivery ? fee : 0;
    pricing.total_cents += pricing.shipping_cents;
  }
  $('#delivery-rate').textContent = fee ? money(fee) : 'Free';
  const threshold = checkoutRules.free_from_cents;
  $('#shipping-hint').textContent = !delivery || pending ? '' : deliveryTime(checkoutRules.days) +
    (threshold && checkoutRules.fee_cents ? ' · Free from '+usd(threshold)+' after discounts, before points.' : '');
  const {percent,discount_cents,limit,redeemed,total_cents} = pricing;
  $('#spend-row').hidden = !limit;
  $('#spend-row span').textContent = 'Use '+limit+' points (−'+usd(limit)+')';
  $('#reward-balance').textContent = member ? member.points+' points'+ ' · Earn '+Math.floor((total_cents-(pricing.shipping_cents || 0))/100)+' on completion' :
    'Sign in before checkout to earn points.';
  const better = offer && percent > offer.percent;
  const kind = pending ? 'Discount' : member?.personal > tierRate(member) ? 'Personal' : 'Member';
  let hint = '';
  if (base) hint = demoHint();
  if (offer) {
    hint = better ? 'Your '+kind.toLowerCase()+' discount is higher.' : '';
    if (delivery && fee && !pending) {
      const regular = offerPrice(total,member,null,spend.checked);
      if (!deliveryFee(total-regular.discount_cents)) {
        hint = 'This code removes free delivery.' + (total_cents > regular.total_cents ?
          ' Remove it to save '+usd(total_cents-regular.total_cents)+'.' : '');
      }
    }
  }
  $('#promo-hint').textContent = hint;
  const savings = $('#savings');
  savings.replaceChildren();
  if (discount_cents) savings.append(element('small',(offer && !better ? offer.code : kind)+' · '+percent+'% off  −'+usd(discount_cents)));
  if (redeemed) savings.append(element('small','Points  −'+usd(redeemed)));
  if (delivery) savings.append(element('small','Delivery  '+(fee ? '+'+usd(fee) : 'Free')));
  $('#due').textContent = total_cents === total ? $('#total').textContent : money(total_cents);
  $('#base-total').hidden = currency === 'USD';
  $('#base-total').textContent = 'Demo rate · Order total in USD '+usd(total_cents);
  promo.disabled = !!offer || checking;
  applyCode.disabled = checking;
  applyCode.textContent = offer ? 'Remove' : 'Apply';
  $('#confirm').disabled = checking || busy;
}

async function startOffers() {
  const id = ++reviewID;
  member = offer = null;
  $('#offers').hidden = !!pending;
  if (pending) {
    offer = pending.offer;
    checking = false;
    showPrice();
    return;
  }
  checking = !!user;
  showPrice();
  try {
    const balance = await getRewards();
    if (id !== reviewID) return;
    member = balance;
    checking = false;
    showPrice();
  } catch {
    if (id === reviewID) notice.textContent = 'Could not load points. Reopen checkout to try again.';
  }
}

promo.onkeydown = event => {
  if (event.key === 'Enter') { event.preventDefault(); applyCode.click(); }
};
applyCode.onclick = async () => {
  if (checking || pending || busy) return;
  notice.textContent = '';
  const id = reviewID;
  if (offer) {
    offer = null;
    promo.value = '';
    showPrice();
    promo.focus();
    return;
  }
  const code = promo.value.trim().toUpperCase();
  checking = true;
  showPrice();
  try {
    if (!/^[A-Z0-9_-]{3,24}$/.test(code)) throw Error('invalid_promotion');
    const p = await findOffer(code);
    if (id !== reviewID) return;
    if (total < p.minimum_cents) notice.textContent = 'This code requires a subtotal of '+usd(p.minimum_cents)+'.';
    else { offer = p; promo.value = code; }
  } catch (e) {
    if (id === reviewID) notice.textContent = e.message === 'invalid_promotion' ? 'Code not found, paused or expired.' : 'Could not check this code. Please try again.';
  } finally {
    if (id === reviewID) {
      checking = false;
      showPrice();
      if (!offer) promo.focus();
    }
  }
};

review.onchange = event => {
  if (event.target.id === 'pay-method' && !checking) notice.textContent = '';
  if (event.target.name === 'delivery' || event.target.id === 'delivery-address') selectDestination();
  showPrice();
};
checkout.onclick = () => {
  if (needsLogin()) return;
  if (!pending) {
    review.reset();
    notice.textContent = '';
  }
  configureCheckout();
  $('#review-note').textContent = (user ? 'Ordering as ' + user.username : base ? 'Demo member' : 'Guest checkout') + ' · No real payment or shipping.';
  selectDestination();
  const summary = $('#summary');
  summary.replaceChildren();
  for (const p of cartProducts()) {
    const q = cart.get(p.id);
    if (!q) continue;
    const row = document.createElement('div');
    row.className = 'line';
    const price = document.createElement('strong');
    price.textContent = money(sale(p),q);
    row.append(q + ' × ' + itemName(p), price);
    summary.append(row);
  }
  startOffers();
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
  if (busy || checking) return;
  if (!pending && !offer && promo.value.trim()) {
    await applyCode.onclick();
    return;
  }
  const delivery = review.elements.delivery.value;
  const address = delivery === 'Demo delivery' ? $('#delivery-address').value : '';
  if (!pending && delivery === 'Demo delivery' && !base && !address) {
    notice.textContent = $('#destination').textContent;
    return;
  }
  pending ??= {cart_version:user ? cartVersion : undefined,checkout_version:checkoutRules.version,payment:$('#pay-method').value,
    pickup_location:delivery === 'Store pickup' ? checkoutRules.address : '',
    address_id:base ? address : Number(address), request_id: crypto.randomUUID(), delivery,
    expected_total_cents:pricing.total_cents, promo:offer?.code || '', redeem:pricing.redeemed,
    pricing, offer, snapshot:cartProducts(), lines:linesOf(cart)};
  saveCart();
  busy = true;
  message.textContent = notice.textContent = '';
  render();
  try {
    const {snapshot,pricing,offer,pickup_location,...order} = pending;
    const res = await submitOrder(order);
    const data = await res.json();
    if (res.ok) {
      message.textContent = 'Order #' + data.id + ' confirmed · ' + usd(data.total_cents);
      $('#result').textContent = 'Order #' + data.id + ' · ' + usd(data.total_cents) + ' · ' + data.delivery + (data.payment ? ' · '+paymentSummary(data) : '');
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
      cartHint = '';
      if (data.error === 'payment_declined') {
        pending = null;
        saveCart();
        notice.textContent = 'Demo card declined. Choose a different payment option and try again.';
        render();
        $('#pay-method').focus({preventScroll:true});
        dialog.scrollTop = dialog.scrollHeight;
        return;
      }
      message.textContent = data.error === 'cart_changed' ? 'Cart changed on another device. Review the latest items before ordering.' :
        data.error === 'checkout_changed' ? 'Shipping or payment options changed. Reopen checkout to review them.' :
        ['address_changed','invalid_address'].includes(data.error) ? 'Address changed. Reopen your account to refresh it.' :
        data.error === 'price_changed' ? 'Prices or rewards changed. Review your total before confirming.' :
        data.error === 'invalid_points' ? 'Points changed. Reopen checkout for the latest balance.' :
        ['invalid_promotion','promotion_minimum'].includes(data.error) ? 'This code no longer applies. Reopen checkout.' :
        data.error === 'stock_unavailable' ? 'Stock changed. Please review your cart.' : 'Order changed. Please check your order history.';
      pending = null;
      saveCart();
      dialog.close();
      if (data.error === 'checkout_changed' && !base) {
        try { checkoutRules = await api('/api/checkout'); }
        catch { location.reload(); return; }
      }
      if (user) await refreshCart();
      await load().catch(() => { message.textContent += ' Reload to update the catalog.'; });
      return;
    } else throw Error();
    pending = null;
    cart.clear();
    cartHint = '';
    saveCart();
    if (user) await refreshCart();
    await load().catch(() => { message.textContent += ' Reload to update stock.'; });
  } catch {
    message.textContent = notice.textContent = 'Could not confirm the order. Retry safely with the same cart.';
  } finally {
    busy = false;
    render();
  }
};

const policyTitles = {privacy:'Privacy policy',terms:'Terms of use'};
function canLeaveDocuments(panel) {
  if (panel.querySelector('.listing[data-unsaved]')) return confirm('Discard unsaved catalog changes?');
  return !panel.querySelector('.documents[data-unsaved]') || confirm('Discard unsaved edits to this document?');
}

function guardDocuments(panel,close) {
  close.onclick = () => {
    if (canLeaveDocuments(panel)) panel.close();
  };
  panel.oncancel = event => {
    if (!canLeaveDocuments(panel)) event.preventDefault();
  };
}

function readDocument(title,text) {
  const modal = element('dialog','','reader');
  modal.setAttribute('aria-label',title);
  const head = element('div','','panel-head');
  const close = element('button','×','plain history-close');
  close.setAttribute('aria-label','Close document');
  close.onclick = () => modal.close();
  modal.onclose = () => modal.remove();
  head.append(element('h2',title),close);
  modal.append(head,element('div',text,'policy-text'));
  document.body.append(modal);
  modal.showModal();
}
function showPolicies(policies) {
  const nav = $('#policies');
  nav.replaceChildren();
  for (const [key,title] of Object.entries(policyTitles)) {
    if (!policies?.[key]) continue;
    const link = element('button',title,'plain');
    link.setAttribute('aria-haspopup','dialog');
    link.onclick = () => readDocument(title,policies[key]);
    nav.append(link);
  }
  nav.hidden = !nav.childElementCount;
}
