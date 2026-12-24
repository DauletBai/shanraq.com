// The demo uses tab storage. Guest carts live in this browser. Account carts
// keep only SKU quantities on the server and a pending retry in the current tab.
const cartKey = () => 'tea-cart:' + (user?.username || '');
let cartVersion = 0, cartSaving = false, cartBlocked = false, cartHint = '';
const cartLocked = () => !!pending || busy || cartSaving || cartBlocked;
const linesOf = items => Array.from(items,([id,quantity]) => ({id,quantity}));

function saveCart() {
  try {
    const key = cartKey();
    if (!user) cartStorage().setItem(key,JSON.stringify({items:[...cart],pending}));
    else if (pending) sessionStorage.setItem(key,JSON.stringify({items:[...cart],pending}));
    else {
      sessionStorage.removeItem(key);
      localStorage.removeItem(key); // Pre-sync browser cart, after migration.
    }
  } catch {
    cartHint = 'Storage unavailable. Keep this tab open until checkout is confirmed.';
  }
}

function replaceItems(items) {
  cart.clear();
  for (const [id,q] of items) cart.set(id,q);
}

let importing = '';
async function restoreCart(guest) {
  importing = '';
  restorePreferences();
  cart.clear();
  pending = null;
  cartHint = '';
  cartBlocked = false;
  try {
    const key = cartKey();
    const saved = JSON.parse((user && sessionStorage.getItem(key)) || cartStorage().getItem(key));
    for (const [id,q] of saved?.items || []) {
      if (Number.isSafeInteger(id) && id > 0 && Number.isInteger(q) && q > 0 && q <= 20 && cart.size < 20) cart.set(id,q);
    }
    if (saved?.pending?.request_id && Array.isArray(saved.pending.lines) && Array.isArray(saved.pending.snapshot)) {
      pending = saved.pending;
    }
  } catch {}
  if (pending) {
    cartVersion = pending.cart_version || 0;
    cartHint = 'Confirmation pending. Retry the same order to check its status.';
    return;
  }
  if (user) {
    cartBlocked = true;
    const saved = await api('/api/account/cart');
    cartVersion = saved.version;
    const legacy = !cartVersion && cart.size;
    if (!legacy) replaceItems(saved.lines.map(({id,quantity}) => [id,quantity]));
    cartBlocked = false;
    // Never merge a guest cart into an existing purchase in progress.
    if (legacy || (!cart.size && guest?.size)) {
      if (!legacy) replaceItems(guest);
      importing = legacy ? 'legacy' : 'guest';
      return;
    }
    if (guest?.size) {
      cartHint = 'Account cart restored. Your separate guest cart stays in this browser.';
      return;
    }
  }
  if (cart.size) cartHint = 'Cart restored. Review current prices and availability before checkout.';
}

async function refreshCart() {
  try {
    const saved = await api('/api/account/cart');
    cartVersion = saved.version;
    replaceItems(saved.lines.map(({id,quantity}) => [id,quantity]));
    cartHint = cart.size ? 'Saved cart refreshed. Review it before checkout.' : '';
  } catch {
    cartBlocked = true;
    cartHint = 'Could not refresh the cart. Reload to check your items.';
  }
}

async function reconcileCart() {
  const next = new Map();
  let adjusted = false;
  for (const [id,q] of cart) {
    const stock = products.find(p => p.id === id)?.stock || 0;
    if (stock) next.set(id,Math.min(stock,q));
    if (stock < q) adjusted = true;
  }
  if (!adjusted && !importing) return;
  if (!await updateCart(next,true)) return;
  if (importing === 'guest') {
    try { localStorage.removeItem('tea-cart:'); } catch {}
  }
  importing = '';
  if (adjusted) cartHint = 'Some items sold out or changed in quantity. Review your cart.';
}

async function updateCart(next,reconciling=false) {
  if (cartSaving || cartBlocked || pending || (busy && !reconciling)) return false;
  cartSaving = true;
  cartHint = '';
  if (!reconciling) message.textContent = '';
  try {
    if (user) {
      // Avoid rebuilding all cards twice for each change.
      cartControls();
      checkout.disabled = true;
      const result = await api('/api/account/cart',{version:cartVersion,lines:linesOf(next)});
      cartVersion = result.version;
    }
    replaceItems(next);
    saveCart();
    return true;
  } catch (error) {
    cartBlocked = true;
    cartHint = error.message === 'cart_changed' ? 'Cart changed on another device. Reload to review it.' :
      error.message === 'stock_unavailable' ? 'Stock changed. Reload to review available quantities.' :
      'Could not verify the saved cart. Reload before continuing.';
    return false;
  } finally {
    cartSaving = false;
    render();
  }
}

function change(p, delta) {
  const count = (cart.get(p.id) || 0) + delta;
  if (count < 0 || count > Math.min(20,p.stock) || (!cart.has(p.id) && cart.size >= 20)) return false;
  const next = new Map(cart);
  if (count) next.set(p.id,count);
  else next.delete(p.id);
  return updateCart(next);
}

function cartControls() {
  $('#cart').inert = cartSaving;
  if (cartSaving) {
    for (const add of document.querySelectorAll('#shelf [data-key^="add"]')) add.disabled = true;
  }
  $('#clear-cart').hidden = !cart.size || !!pending;
  $('#clear-cart').disabled = cartLocked();
  $('#reload-cart').hidden = !cartBlocked;
  $('#cart-status').textContent = cartSaving ? 'Saving cart…' : cartHint ||
    (cart.size && !pending ? user ? 'Saved to your account' : base ? 'Saved in this tab' : 'Saved in this browser' : '');
}
$('#clear-cart').onclick = () => {
  if (confirm('Remove all items from your cart?')) updateCart(new Map());
};
$('#reload-cart').onclick = () => location.reload();

function laterButton(p) {
  const button = element('button','Save for later','cart-link');
  button.type = 'button';
  button.disabled = cartLocked();
  button.setAttribute('aria-label','Save for later · '+itemName(p));
  button.onclick = async () => {
    if (cartLocked() || needsLogin()) return;
    const id = family(p), quantity = cart.get(p.id);
    button.disabled = true;
    const ok = await saveChange({action:'favorite',id},() => {
      favorites.add(id);
      savePreferences();
    },message);
    button.disabled = cartLocked();
    if (ok && cart.get(p.id) === quantity && !dialog.open && await change(p,-quantity)) {
      message.textContent = p.name+' saved to Favorites. Choose a size when you return.';
    }
  };
  return button;
}
