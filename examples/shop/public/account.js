function cartStorage() { return localStorage; }
async function getCatalog() { return api('/api/products'); }
function submitOrder(order) {
  return fetch(user ? '/api/account/orders' : '/api/orders', {
    method:'POST',headers:{'Content-Type':'application/json','X-Shanraq-Request':'1','X-Shop-Account':user?.username || ''},
    body:JSON.stringify(order),signal:AbortSignal.timeout(10000)
  });
}

const panel = $('#panel'), credentials = $('#credentials'), editor = $('#editor');
const records = $('#records'), feedback = $('#feedback');
let registering = false, view, editing, loading = false;
const errors = {
  unauthorized:'Check your username and password.',
  invalid_username:'Use 3–64 letters, numbers, dots, underscores or hyphens. Start with a letter or number.',
  invalid_password:'Choose a password of at least 15 characters.',
  username_taken:'This username is taken. Try another one.',
  too_many_attempts:'Please wait a minute before trying again.',
  product_changed:'The product or stock changed. Reopen Products to get the latest version.',
  order_changed:'This order changed. Reopen All orders to refresh it.',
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

function element(tag, text, className='') {
  const node = document.createElement(tag);
  node.className = className;
  node.textContent = text;
  return node;
}
function button(label, task, plain=false) {
  const node = element('button',label,plain ? 'plain' : '');
  node.onclick = () => execute(task);
  return node;
}

function edit(product) {
  editing = product;
  const fields = editor.elements;
  editor.reset();
  if (product) {
    for (const key of ['name','origin','description','stock']) fields[key].value = product[key];
    fields.price.value = (product.cents/100).toFixed(2);
    fields.archived.checked = product.archived;
  }
  records.hidden = true;
  editor.hidden = false;
  fields.name.focus();
}
$('#cancel-edit').onclick = () => execute(() => show('admin/products'));
editor.onsubmit = event => {
  event.preventDefault();
  execute(async () => {
    const fields = editor.elements;
    await api('/api/admin/products',{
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

function record(title, value) {
  const row = element('div','','record');
  const head = element('div','','record-head');
  head.append(element('strong',title),element('strong',money(value)));
  row.append(head);
  records.append(row);
  return row;
}
function orderRow(o) {
  const row = record('Order #' + o.id + ' · ' + o.status,o.total_cents);
  row.append(element('div',o.items),element('small',new Date(o.created).toLocaleString('en-US') + ' · ' + o.delivery));
  if (view !== 'admin/orders') return;
  row.append(element('small',o.customer || 'Guest'));
  if (!['placed','processing'].includes(o.status)) return;
  const actions = element('div','','options');
  async function transition(to) {
    if (to === 'cancelled' && !confirm('Cancel order #' + o.id + ' and return its items to stock?')) return;
    await api('/api/admin/orders',{id:o.id,from:o.status,to});
    await show(view);
    if (to === 'cancelled') await load();
  }
  const start = o.status === 'placed';
  actions.append(button(start ? 'Start processing' : 'Complete order',() => transition(start?'processing':'completed')),
    button('Cancel order',() => transition('cancelled'),true));
  row.append(actions);
}

async function show(next, before) {
  view = next;
  editor.hidden = true;
  records.hidden = false;
  for (const tab of document.querySelectorAll('[data-view]')) tab.setAttribute('aria-pressed',tab.dataset.view === view);
  if (!before) {
    records.replaceChildren();
    panel.scrollTop = 0;
  }
  const list = await api('/api/' + view + (before ? '?before=' + before : ''));
  if (!before) records.replaceChildren();
  else $('#older')?.remove();
  if (view === 'admin/products') {
    records.append(button('Add product',() => edit(null)));
    for (const p of list) {
      const row = record(p.name,p.cents);
      row.append(element('div',p.origin), element('small',(p.archived ? 'Archived · ' : '') + p.stock + ' in stock'));
      const actions = element('div','','options');
      actions.append(button('Edit product',() => edit(p),true));
      row.append(actions);
    }
  } else {
    if (!list.length && !before) records.textContent = 'No orders yet. Your signed-in purchases will appear here.';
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
  user = await api('/auth/me');
  restoreCart();
  await refreshStore();
}
start().catch(() => { message.textContent = 'Cannot load the store. Check the connection and reload.'; });
