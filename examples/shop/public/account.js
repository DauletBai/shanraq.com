function cartStorage() { return localStorage; }
async function getCatalog() { return api('/api/products'); }
function getRewards() { return user ? api('/api/account/rewards') : null; }
function findOffer(code) { return api('/api/promotion',{code}); }
function submitOrder(order) {
  return fetch(user ? '/api/account/orders' : '/api/orders', {
    method:'POST',headers:{'Content-Type':'application/json','X-Shanraq-Request':'1','X-Shop-Account':user?.username || ''},
    body:JSON.stringify(order),signal:AbortSignal.timeout(10000)
  });
}

const panel = $('#panel'), credentials = $('#credentials'), editor = $('#editor');
const records = $('#records'), feedback = $('#feedback');
const settings = $('#settings');
let registering = false, view, editing, loading = false, store;
const errors = {
  code_taken:'This code already has different terms. Choose a new code.',
  invalid_promotion:'Check the code, percentage, minimum and expiration date.',
  inventory_changed:'Stock changed. Reopen Inventory before saving a new count.',
  invalid_inventory:'Enter whole numbers from 0 to 1,000,000.',
  unauthorized:'Check your username and password.',
  invalid_username:'Use 3–64 letters, numbers, dots, underscores or hyphens. Start with a letter or number.',
  invalid_password:'Choose a password of at least 15 characters.',
  username_taken:'This username is taken. Try another one.',
  too_many_attempts:'Please wait a minute before trying again.',
  product_changed:'The product or stock changed. Reopen Products to get the latest version.',
  order_changed:'This order changed. Reopen your orders to refresh the status.',
  duplicate_variant:'This option already exists. Choose another variant label.',
  invalid_settings:'Check the store name, headline and introduction.',
  settings_changed:'Storefront settings changed. Reopen Storefront to refresh.',
  invalid_photo:'Choose a JPEG or PNG up to 1 MiB and 1600 × 1600 px.',
  invalid_product:'Review the product details, price and stock.',
  cookies:'Please allow session cookies and use localhost or HTTPS.',
  forbidden:'Access denied. Sign in with the right account.'
};

async function api(path, data) {
  const options = {cache:'no-store',signal:AbortSignal.timeout(10000)};
  if (data) Object.assign(options,{method:'POST',headers:{'Content-Type':'application/json','X-Shanraq-Request':'1'},body:JSON.stringify(data)});
  const res = await fetch(path, options);
  if (res.status === 401 && path === '/auth/me') return null;
  if (!res.ok) {
    const problem = await res.json();
    throw new Error(problem.error);
  }
  return res.status === 200 ? res.json() : null;
}

async function execute(task) {
  if (loading) return;
  loading = true;
  feedback.textContent = '';
  panel.setAttribute('aria-busy','true');
  try { await task(); }
  catch (e) {
    if (e.message === 'unauthorized' && user) {
      location.reload();
      return;
    }
    feedback.textContent = errors[e.message] || 'Could not finish. Check the connection and try again.';
    feedback.scrollIntoView({block:'nearest'});
  } finally {
    loading = false;
    panel.removeAttribute('aria-busy');
  }
}

function setMode(create) {
  registering = create;
  $('#panel-title').textContent = $('#login').textContent = create ? 'Create account' : 'Sign in';
  $('#mode').textContent = create ? 'I already have an account' : 'Create an account';
  $('#hint').hidden = !create;
  credentials.elements.password.autocomplete = create ? 'new-password' : 'current-password';
  credentials.querySelector('p').textContent = create ? 'Use fictional details for this demo.' : 'Sign in to keep a history of your demo orders.';
  feedback.textContent = '';
}
$('#mode').onclick = () => setMode(!registering);
$('#dismiss').onclick = () => panel.close();
panel.onclose = () => credentials.reset();
async function openAccount() {
  if (!panel.open) panel.showModal();
  credentials.hidden = !!user;
  $('#dashboard').hidden = !user;
  if (user) {
    $('#panel-title').textContent = 'My account';
    $('#user').textContent = user.username;
    for (const tab of document.querySelectorAll('[data-view^="admin"]')) tab.hidden = !user.roles?.includes('admin');
    await show('account/orders');
  } else setMode(false);
}
$('#account').onclick = () => execute(openAccount);

credentials.onsubmit = event => {
  event.preventDefault();
  execute(async () => {
    const data = Object.fromEntries(new FormData(credentials));
    if (registering) {
      await api('/auth/register',data);
      setMode(false);
    }
    await api('/auth/login',data);
    const identity = await api('/auth/me');
    if (!identity) throw Error('cookies');
    // Carry a guest cart over only if the destination account has no saved cart.
    const guest = !pending && new Map(cart);
    user = identity;
    restoreCart();
    if (guest && !cart.size && !pending) {
      for (const [id,q] of guest) cart.set(id,q);
      try { localStorage.removeItem('tea-cart:'); } catch {}
      saveCart();
    }
    await refreshStore();
    credentials.reset();
    if (panel.open) await openAccount();
  });
};
$('#logout').onclick = () => execute(async () => {
  await api('/auth/logout',{});
  location.reload();
});

function button(label, task, plain=false) {
  const node = element('button',label,plain ? 'plain' : '');
  node.onclick = () => execute(task);
  return node;
}

function salePreview() {
  const f = editor.elements;
  const cents = Math.round(f.price.valueAsNumber * 100);
  $('#sale-price').textContent = cents > 0 && f.discount.validity.valid ?
    usd(Math.max(1,Math.round(cents * (100 - f.discount.valueAsNumber) / 100))) : '—';
}
editor.oninput = salePreview;
function edit(product, variant=false) {
  editing = variant ? {parent_id:family(product)} : product;
  const fields = editor.elements;
  editor.reset();
  $('#edit-title').textContent = variant ? 'Add variant' : product ? 'Edit product' : 'Add product';
  $('#remove-photo').hidden = variant || !product?.has_photo;
  fields.variant.required = !!editing?.parent_id;
  if (product) {
    for (const key of ['name','origin','description','stock','category','variant','discount']) fields[key].value = product[key];
    fields.price.value = (product.cents/100).toFixed(2);
    fields.archived.checked = !variant && product.archived;
    if (variant) {
      fields.variant.value = '';
      fields.stock.value = 0;
    }
  }
  salePreview();
  records.hidden = true;
  editor.hidden = false;
  (variant ? fields.variant : fields.name).focus();
}
$('#cancel-edit').onclick = () => execute(() => show('admin/products'));
editor.onsubmit = event => {
  event.preventDefault();
  execute(async () => {
    const fields = editor.elements;
    const file = fields.photo.files[0];
    if (file && (file.size > 1048576 || !file.size || fields.remove_photo.checked)) throw Error('invalid_photo');
    const photo = file ? await new Promise((resolve,reject) => {
      const reader = new FileReader();
      reader.onload = () => resolve(reader.result.split(',')[1]);
      reader.onerror = () => reject(Error('invalid_photo'));
      reader.readAsDataURL(file);
    }) : undefined;
    await api('/api/admin/products',{
      photo,remove_photo:fields.remove_photo.checked,parent_id:editing?.parent_id || 0,
      category:fields.category.value, variant:fields.variant.value, discount:fields.discount.valueAsNumber,
      id:editing?.id || 0, version:editing?.version || 0, name:fields.name.value,
      origin:fields.origin.value, description:fields.description.value,
      cents:Math.round(fields.price.valueAsNumber*100), stock:fields.stock.valueAsNumber,
      archived:fields.archived.checked
    });
    await show('admin/products');
    await load();
    feedback.textContent = 'Product saved.';
  });
};

settings.onsubmit = event => {
  event.preventDefault();
  execute(async () => {
    store = await api('/api/admin/storefront',{...Object.fromEntries(new FormData(settings)),version:store.version});
    applyStorefront(store);
    render();
    feedback.textContent = 'Storefront saved.';
  });
};

function record(title, value) {
  const row = element('div','','record');
  const head = element('div','','record-head');
  head.append(element('strong',title),element('strong',usd(value)));
  row.append(head);
  records.append(row);
  return row;
}
function orderRow(o) {
  const admin = view === 'admin/orders';
  const row = orderReceipt(o);
  records.append(row);
  if (admin) row.append(element('small',o.customer || 'Guest'));
  const actions = element('div','','options');
  async function transition(to) {
    const path = admin ? '/api/admin/orders' : '/api/account/orders/cancel';
    await api(path,{id:o.id,from:o.status,to});
    await show(view);
    if (to === 'cancelled') {
      message.textContent = feedback.textContent = 'Order #' + o.id + ' cancelled.';
      await load();
    }
  }
  if (!admin) actions.append(buyAgain(o,panel));
  const start = o.status === 'placed';
  if (admin && (start || o.status === 'processing')) {
    actions.append(button(start ? 'Start processing' : 'Complete order',() => transition(start?'processing':'completed')));
  }
  if (start || (admin && o.status === 'processing')) {
    actions.append(button('Cancel order',() => confirmCancellation(o) && transition('cancelled'),true));
  }
  if (actions.childElementCount) row.append(actions);
}

async function show(next, before) {
  view = next;
  editor.hidden = settings.hidden = true;
  records.hidden = false;
  for (const tab of document.querySelectorAll('[data-view]')) tab.setAttribute('aria-pressed',tab.dataset.view === view);
  if (!before) {
    records.replaceChildren();
    panel.scrollTop = 0;
  }
  if (view === 'admin/inventory' || view === 'admin/sales' || view === 'admin/promotions') {
    const ops = await import('/operations.js');
    const display = ops[view.slice(6)];
    await display(records,{
      run:execute,
      promotions:() => api('/api/admin/promotions'),
      offer:p => api('/api/admin/promotions',p),
      inventory:() => api('/api/admin/inventory'),
      save:change => api('/api/admin/inventory',change),
      sales:days => api('/api/admin/sales?days=' + days),
      notify:text => { feedback.textContent = text; }
    });
    return;
  }
  if (view === 'admin/storefront') {
    store = await api('/api/storefront');
    for (const field of settings.elements) if (field.name) field.value = store[field.name];
    records.hidden = true;
    settings.hidden = false;
    return;
  }
  const list = await api('/api/' + view + (before ? '?before=' + before : ''));
  if (!before) records.replaceChildren();
  else $('#older')?.remove();
  if (view === 'admin/products') {
    $('#categories').replaceChildren(...[...new Set(list.map(p => p.category))].sort().map(name => new Option(name,name)));
    list.sort((a,b) => family(a)-family(b) || a.id-b.id);
    records.append(button('Add product',() => edit(null)));
    for (const p of list) {
      const row = record(itemName(p),sale(p));
      row.append(element('small',p.category + (p.discount ? ' · ' + p.discount + '% off ' + usd(p.cents) : '') + (p.has_photo ? ' · Photo' : '')));
      row.append(element('div',p.origin), element('small',(p.archived ? 'Archived · ' : '') + p.stock + ' in stock'));
      const actions = element('div','','options');
      actions.append(button('Edit product',() => edit(p),true));
      if (!p.parent_id) actions.append(button('Add variant',() => edit(p,true),true));
      row.append(actions);
    }
  } else {
    if (!before && view === 'account/orders') records.append(rewardCard(await getRewards()));
    if (!list.length && !before) records.append(element('p','No orders yet.'));
    list.forEach(orderRow);
    if (list.length === 20) {
      const older = button('Older orders',() => show(view,list.at(-1).id),true);
      older.id = 'older';
      records.append(older);
    }
  }
}
for (const tab of document.querySelectorAll('[data-view]')) tab.onclick = () => execute(() => show(tab.dataset.view));

async function refreshStore() {
  $('#account').textContent = user ? 'Account' : 'Sign in';
  $('#account').hidden = false;
  $('#account').disabled = false;
  message.textContent = '';
  await load();
}
async function start() {
  [user,store] = await Promise.all([api('/auth/me'), api('/api/storefront')]);
  applyStorefront(store);
  restoreCart();
  await refreshStore();
}
start().catch(() => { message.textContent = 'Cannot load the store. Check the connection and reload.'; });
