// The docs demo keeps fictional addresses in the tab. The standalone shop
// fetches the signed-in customer's data and never caches addresses in the cart.
let addresses = [];
if (base) {
  try {
    const list = JSON.parse(sessionStorage.getItem('tea-addresses'));
    if (Array.isArray(list)) addresses = list;
  } catch {}
}

function applyProfile(profile) {
  addresses = profile.addresses;
  favorites.clear();
  ratings.clear();
  for (const id of profile.favorites) favorites.add(id);
  for (const review of profile.reviews) ratings.set(review.id,review);
}

async function syncProfile() {
  if (user) applyProfile(await api('/api/account/profile'));
}

function needsLogin() {
  if (base || user) return false;
  $('#account').click();
  return true;
}

let saving = false;
async function saveChange(change, local, status) {
  if (saving) return false;
  saving = true;
  status.textContent = '';
  try {
    if (user) {
      applyProfile(await api('/api/account/profile',change));
      render();
    } else {
      local();
    }
    return true;
  } catch (e) {
    if (['unauthorized','forbidden'].includes(e.message)) {
      location.reload();
      return false;
    }
    status.textContent = e.message === 'address_changed' ? 'Address changed. Reopen your address book.' :
      e.message === 'address_limit' ? 'You can save up to 10 addresses.' : 'Could not save changes. Please try again.';
    status.scrollIntoView({block:'nearest'});
    return false;
  } finally {
    saving = false;
  }
}

function showCustomerSection(view, container) {
  container.replaceChildren();
  if (view === 'addresses') return addressBook(container);
  const reviews = view === 'reviews';
  const ids = reviews ? ratings : favorites;
  for (const tea of products) {
    if (tea.parent_id || !ids.has(tea.id)) continue;
    const row = element('a','','saved-tea');
    row.href = productURL(tea);
    const image = new Image(64,64);
    image.alt = '';
    image.src = productPhoto(tea) || $('.brand img').src;
    image.onerror = () => image.remove();
    const body = element('div');
    body.append(element('strong',tea.name));
    const rating = ratings.get(tea.id);
    if (reviews) body.append(element('small','★ ' + rating.stars + '/5 · ' + rating.text));
    else body.append(element('small',tea.origin));
    row.append(image,body,element('span','→'));
    container.append(row);
    if (!reviews) container.append(favoriteActions(tea,container));
  }
  if (!container.childElementCount) container.append(element('p',reviews ?
    'Open a tea and write your first review.' : 'Tap a heart in the shop to save your favorite teas.'));
}

function favoriteActions(tea,container) {
  const actions = element('div','','favorite-actions');
  const sizes = document.createElement('select');
  sizes.setAttribute('aria-label','Size for '+tea.name);
  const variants = products.filter(p => family(p) === tea.id);
  for (const p of variants) {
    const option = new Option(p.variant+' · '+(p.stock ? money(sale(p)) : 'Sold out'),p.id);
    option.disabled = !p.stock;
    sizes.add(option);
  }
  const add = element('button','Add to cart');
  const remove = element('button','Remove','plain');
  remove.setAttribute('aria-label','Remove '+tea.name+' from favorites');
  const status = element('small');
  status.setAttribute('role','status');
  const selected = () => variants.find(p => p.id === Number(sizes.value));
  const available = p => p && (cart.get(p.id) || 0) < Math.min(p.stock,20) && (cart.has(p.id) || cart.size < 20);
  const first = variants.find(available) || variants.find(p=>p.stock) || tea;
  sizes.value = first.id;
  function syncButton() {
    add.disabled = cartLocked() || !available(selected());
    add.textContent = !selected()?.stock ? 'Sold out' : !available(selected()) ? 'Limit reached' : 'Add to cart';
  }
  sizes.onchange = () => { status.textContent = ''; syncButton(); };
  syncButton();
  add.onclick = async () => {
    add.disabled = remove.disabled = sizes.disabled = true;
    const p = selected();
    status.textContent = await change(p,1) ? 'Added '+itemName(p)+' to your cart.' : cartHint || 'Review your cart before adding more.';
    remove.disabled = sizes.disabled = false;
    syncButton();
  };
  remove.onclick = async () => {
    remove.disabled = add.disabled = true;
    if (await saveChange({action:'unfavorite',id:tea.id},() => {
      favorites.delete(tea.id);
      savePreferences();
    },status) && actions.isConnected) {
      showCustomerSection('favorites',container);
    } else {
      remove.disabled = false;
      syncButton();
    }
  };
  actions.append(sizes,add,remove,status);
  return actions;
}

function addressBook(container) {
  const note = element('p','Use fictional addresses only. Your selection appears on the demo receipt.');
  const status = element('p','','address-status');
  status.setAttribute('role','alert');
  const add = element('button','Add address');
  add.onclick = () => edit();
  const form = $('#address-template').content.firstElementChild.cloneNode(true);
  const list = element('div');
  function edit(entry) {
    form.hidden = false;
    add.hidden = list.hidden = true;
    form.elements.nickname.value = entry?.label || '';
    form.elements.address.value = entry?.address || '';
    form.elements.nickname.focus();
    form.onsubmit = async event => {
      event.preventDefault();
      const label = form.elements.nickname.value.trim(), address = form.elements.address.value.trim();
      if (!label || !address) {
        status.textContent = 'Enter a label and an address.';
        return;
      }
      await update({action:'address',id:entry?.id || 0,label,address});
    };
  }
  async function update(change) {
    const saved = await saveChange(change,() => {
      const next = addresses.filter(a => a.id !== change.id);
      if (change.action === 'address') next.unshift({id:crypto.randomUUID(),label:change.label,address:change.address});
      sessionStorage.setItem('tea-addresses',JSON.stringify(next));
      addresses = next;
    },status);
    if (saved && form.isConnected) addressBook(container);
  }
  form.querySelector('[type=button]').onclick = () => addressBook(container);
  for (const entry of addresses) {
    const row = element('div','','record');
    const actions = element('div','','options');
    const editButton = element('button','Edit','plain'), remove = element('button','Delete','plain');
    editButton.onclick = () => edit(entry);
    remove.onclick = () => {
      if (confirm('Delete this saved address?')) update({action:'delete-address',id:entry.id});
    };
    actions.append(editButton,remove);
    row.append(element('strong',entry.label),element('small',entry.address),actions);
    list.append(row);
  }
  add.hidden = addresses.length >= 10;
  container.replaceChildren(note,list,add,form,status);
}

function selectDestination() {
  const select = $('#delivery-address');
  const delivery = review.elements.delivery.value === 'Demo delivery';
  const previous = String(pending?.address_id || select.value);
  select.replaceChildren(...addresses.map(a => new Option(a.label,a.id)));
  if (addresses.some(a => String(a.id) === previous)) select.value = previous;
  select.hidden = !delivery || !addresses.length || !!pending;
  select.disabled = select.hidden;
  $('#destination').textContent = !delivery ? (pending?.pickup_location || checkoutRules.address) :
    addresses.find(a => String(a.id) === (pending ? previous : select.value))?.address ||
    (pending ? 'Delivery address from your original request.' :
      base ? 'Sample address · 24 Jasmine Lane' : 'Save an address in Account → Addresses' + (checkoutRules.pickup ? ', or choose pickup.' : '.'));
}
