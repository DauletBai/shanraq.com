// Demo preferences belong to one tab and shopper. Sizes share a product family.
const favorites = new Set(), ratings = new Map();
const preferenceKey = () => 'tea-preferences:' + (user?.username || '');
const favoriteFilter = $('#favorites');
let favoritesOnly = false;

function restorePreferences() {
  favorites.clear();
  ratings.clear();
  favoritesOnly = false;
  try {
    const saved = JSON.parse(sessionStorage.getItem(preferenceKey()));
    for (const id of saved?.favorites || []) {
      if (Number.isSafeInteger(id) && id > 0) favorites.add(id);
    }
    for (const [id,rating] of saved?.ratings || []) {
      if (Number.isSafeInteger(id) && id > 0 && Number.isInteger(rating?.stars) &&
          rating.stars >= 1 && rating.stars <= 5 && typeof rating.text === 'string' &&
          rating.text.trim() && rating.text.length <= 500) ratings.set(id,rating);
    }
  } catch {} // Storage can be disabled.
}

function savePreferences() {
  try {
    sessionStorage.setItem(preferenceKey(),JSON.stringify({favorites:[...favorites],ratings:[...ratings]}));
  } catch {
    message.textContent = 'Storage unavailable. Favorites and reviews will be lost on reload.';
  }
  render();
}

favoriteFilter.onclick = () => {
  favoritesOnly = !favoritesOnly;
  render();
};

function showFavoriteCount() {
  const count = products.filter(p => !p.parent_id && favorites.has(p.id)).length;
  favoriteFilter.querySelector('span').textContent = count;
  favoriteFilter.setAttribute('aria-label','Favorites (' + count + ')');
  favoriteFilter.setAttribute('aria-pressed',favoritesOnly);
  favoriteFilter.title = favoritesOnly ? 'Show all teas' : 'Show favorites';
  $('#empty span').textContent = favoritesOnly && !count ? 'Tap a heart to save a tea.' : 'No matching products.';
}

function decorateProduct(card,p) {
  const id = family(p);
  const heart = card.querySelector('.favorite');
  heart.append($('#favorites svg').cloneNode(true));
  heart.dataset.key = 'favorite' + id;
  heart.title = favorites.has(id) ? 'Remove from favorites' : 'Add to favorites';
  heart.setAttribute('aria-label','Favorite ' + p.name);
  heart.setAttribute('aria-pressed',favorites.has(id));
  heart.onclick = () => {
    if (needsLogin()) return;
    const action = favorites.has(id) ? 'unfavorite' : 'favorite';
    if (favoritesOnly) favoriteFilter.focus({preventScroll:true});
    saveChange({action,id},() => {
      if (favorites.has(id)) favorites.delete(id);
      else favorites.add(id);
      savePreferences();
    },message);
  };

  const rating = ratings.get(id);
  const rate = card.querySelector('.rate');
  rate.dataset.key = 'rate' + id;
  rate.textContent = rating ? '★ ' + rating.stars + '/5 · Your review' : '☆ Write a review';
  rate.setAttribute('aria-label',rate.textContent + ' · ' + p.name);
  rate.onclick = () => openRating(p);
  if (detail && rating) {
    const quote = card.querySelector('blockquote');
    quote.textContent = rating.text;
    quote.hidden = false;
  }

  const display = card.querySelector('.display');
  const zoom = card.querySelector('.zoom');
  zoom.setAttribute('aria-label','Open gallery for ' + p.name);
  zoom.onclick = () => openGallery(p,display);
  const src = productPhoto(p);
  if (src) {
    const image = new Image();
    image.alt = p.has_photo ? p.name : p.name + ' · brewed tea and loose leaves';
    image.loading = 'lazy';
    image.onerror = () => image.remove();
    image.src = src;
    display.prepend(image);
  }
}

const gallery = $('#gallery');
gallery.querySelector('.history-close').onclick = () => gallery.close();

function galleryURL(p,i) {
  if (base) return p.extra?.[i];
  return p.gallery?.[i] ? '/api/photo?id='+p.id+'&slot='+(i+1)+'&v='+p.version : '';
}

function openGallery(p,display) {
  const stage = gallery.querySelector('.stage');
  const tin = display.querySelector('.tin').cloneNode(true);
  const image = display.querySelector(':scope > img');
  const slides = image ? [image.cloneNode()] : [];
  for (let i=0;i<3;i++) {
    const src = galleryURL(p,i);
    if (!src) continue;
    const photo = new Image();
    photo.src = src;
    photo.alt = itemName(p)+' · photo '+(i+1);
    slides.push(photo);
  }
  slides.push(tin);
  const prev = $('#prev-photo'), next = $('#next-photo');
  let index = 0;
  function show(i) {
    index = (i + slides.length) % slides.length;
    stage.replaceChildren(slides[index]);
    const label = slides[index] === tin ? 'Tea tin' : slides[index].alt;
    $('#caption').textContent = label + ' · ' + (index+1) + ' / ' + slides.length;
    prev.hidden = next.hidden = slides.length < 2;
  }
  if (image) slides[0].onerror = () => { slides.shift(); show(0); };
  $('#gallery-title').textContent = itemName(p);
  stage.className = 'stage display ' + display.closest('article').className;
  prev.onclick = () => show(index-1);
  next.onclick = () => show(index+1);
  gallery.onkeydown = event => {
    if (event.key === 'ArrowLeft') prev.click();
    if (event.key === 'ArrowRight') next.click();
  };
  show(0);
  gallery.showModal();
}

const ratingDialog = $('#rating'), ratingForm = $('#rating-form'), comment = $('#comment');
ratingDialog.querySelector('.history-close').onclick = () => ratingDialog.close();
for (let i=1; i<=5; i++) {
  const label = element('label','★');
  const input = document.createElement('input');
  input.type = 'radio';
  input.name = 'stars';
  input.value = i;
  input.required = true;
  input.setAttribute('aria-label',i + (i === 1 ? ' star' : ' stars'));
  label.append(input);
  $('#stars').append(label);
}
comment.oninput = () => comment.setCustomValidity('');

function openRating(p) {
  if (needsLogin()) return;
  const status = $('#rating-status');
  status.textContent = '';
  $('#rating p').textContent = user ? 'One private review per tea, saved to your account across tin sizes.' :
    'One demo review per tea, shared across tin sizes. Only visible in this tab.';
  const id = family(p), prior = ratings.get(id);
  $('#rating-title').textContent = 'Review ' + p.name;
  ratingForm.reset();
  comment.setCustomValidity('');
  if (prior) {
    ratingForm.elements.stars.value = String(prior.stars);
    comment.value = prior.text;
  }
  $('#remove-rating').hidden = !prior;
  $('#remove-rating').onclick = async () => {
    if (!confirm('Delete your review of ' + p.name + '?')) return;
    if (await saveChange({action:'delete-review',id},() => {
      ratings.delete(id);
      savePreferences();
    },status)) ratingDialog.close();
  };
  ratingForm.onsubmit = async event => {
    event.preventDefault();
    const text = comment.value.trim();
    if (!text) {
      comment.setCustomValidity('Please write a review.');
      comment.reportValidity();
      return;
    }
    const stars = Number(ratingForm.elements.stars.value);
    if (await saveChange({action:'review',id,stars,text},() => {
      ratings.set(id,{stars,text});
      savePreferences();
    },status)) ratingDialog.close();
  };
  ratingDialog.showModal();
}

function productPhoto(p) {
  return p.has_photo ? '/api/photo?id=' + p.id + '&v=' + p.version : p.photo;
}
