const mast = document.querySelector('.mast');
const topics = [...document.querySelectorAll('.guide aside a[href^="#"]')]
  .map(link => ({ link, section: document.getElementById(link.hash.slice(1)) }))
  .filter(topic => topic.section);
let currentTopic;
let destination = location.hash;

function updateNavigation(event) {
  mast.classList.toggle('scrolled', scrollY > 0);
  if (!topics.length) return;

  const bottom = scrollY > 0 && scrollY + innerHeight >= document.documentElement.scrollHeight - 1;
  const readingLine = Math.min(240, Math.max(100, innerHeight * 0.3));
  let active;
  if (bottom) {
    // Several short sections can share the same final scroll position.
    active = topics.find(topic => topic.link.hash === destination) ?? topics.at(-1);
  } else {
    active = topics.findLast(topic => topic.section.getBoundingClientRect().top <= readingLine) ?? topics[0];
    if (event?.type === 'scroll') destination = '';
  }
  if (currentTopic === active && event?.type !== 'resize') return;
  currentTopic?.link.removeAttribute('aria-current');
  active.link.setAttribute('aria-current', 'location');
  currentTopic = active;
  // Reveal the active command without moving the article.
  const menu = active.link.parentElement;
  if (menu.scrollHeight > menu.clientHeight) {
    const top = active.link.offsetTop;
    const bottom = top + active.link.offsetHeight;
    if (top < menu.scrollTop) menu.scrollTop = active === topics[0] ? 0 : top;
    else if (bottom > menu.scrollTop + menu.clientHeight) menu.scrollTop = bottom - menu.clientHeight;
  }
}

window.addEventListener('scroll', updateNavigation, { passive: true });
window.addEventListener('resize', updateNavigation);
window.addEventListener('pageshow', updateNavigation);
function followAnchor() {
  // The original Go overview used these fragments on the root page.
  if (location.pathname === '/' && /^#(features|quickstart|operations|studio-title|tab-[0-2]|panel-[0-2])$/.test(location.hash)) {
    location.replace('/go' + location.search + location.hash);
    return;
  }
  destination = location.hash;
  updateNavigation();
}
window.addEventListener('hashchange', followAnchor);
// Revisiting the same anchor after manual scrolling does not fire hashchange.
for (const { link } of topics) {
  link.addEventListener('click', () => {
    if (link.hash === location.hash) requestAnimationFrame(followAnchor);
  });
}
followAnchor();

const menu = document.querySelector('.menu');
const nav = document.querySelector('#nav');
function closeBranches(except) {
  for (const item of nav.querySelectorAll('details[open]')) {
    if (item !== except) item.open = false;
  }
}
function toggleMenu(open) {
  if (!open) closeBranches();
  menu.setAttribute('aria-expanded', String(open));
  nav.classList.toggle('open', open);
}
menu.onclick = () => {
  const open = !nav.classList.contains('open');
  toggleMenu(open);
  if (open) nav.querySelector('a').focus({ preventScroll: true });
};

const pageLink = nav.querySelector('[aria-current="page"]');
const sectionLinks = [...nav.querySelectorAll('a[href*="#"]')].filter(a => a.pathname === location.pathname);
function markSection() {
  const hash = location.hash === '#group-commit' ? '#benchmarks' : location.hash;
  const selected = sectionLinks.find(a => a.hash === hash);
  for (const a of sectionLinks) a.removeAttribute('aria-current');
  if (selected) {
    pageLink?.removeAttribute('aria-current');
    selected.setAttribute('aria-current', 'location');
  } else {
    pageLink?.setAttribute('aria-current', 'page');
  }
}
window.addEventListener('hashchange', markSection);
markSection();
document.addEventListener('click', event => {
  if (menu.contains(event.target)) return;
  if (!nav.contains(event.target) || event.target.closest('a')) toggleMenu(false);
  else closeBranches(event.target.closest('details'));
});

document.addEventListener('focusin', event => {
  if (nav.contains(event.target)) {
    if (event.target.matches(':focus-visible')) closeBranches(event.target.closest('details'));
  } else if (!menu.contains(event.target)) toggleMenu(false);
});
matchMedia('(max-width: 960px)').addEventListener('change', () => toggleMenu(false));
const dialog = document.querySelector('dialog');
const field = dialog.querySelector('input');
const entries = [...dialog.querySelectorAll('a')];
const results = () => entries.filter(link => !link.hidden);
function filter() {
  const query = field.value.trim().toLowerCase();
  for (const link of entries) link.hidden = !link.textContent.toLowerCase().includes(query);
  dialog.querySelector('p').hidden = results().length > 0;
}
field.oninput = filter;
function search() {
  toggleMenu(false);
  field.value = '';
  filter();
  dialog.showModal();
  field.focus();
}
document.querySelector('.search').onclick = search;
if (!/Mac|iPhone|iPad/.test(navigator.platform)) document.querySelector('kbd').textContent = 'Ctrl K';
dialog.onclick = event => {
  if (event.target === dialog || event.target.closest('a')) dialog.close();
};
document.addEventListener('keydown', event => {
  if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k') {
    event.preventDefault();
    if (!dialog.open) search();
  }
  if (event.key === 'Escape' && !dialog.open) {
    const branch = nav.querySelector('details[open]');
    if (branch) {
      branch.open = false;
      branch.querySelector('summary').focus();
    } else if (nav.classList.contains('open')) {
      toggleMenu(false);
      menu.focus();
    }
  }
  if (!dialog.open) return;
  const links = results();
  if (event.key === 'Enter' && event.target === field) {
    event.preventDefault();
    links[0]?.click();
  }
  if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
    event.preventDefault();
    const next = links.indexOf(event.target) + (event.key === 'ArrowDown' ? 1 : -1);
    (links[next] || field).focus();
  }
});

for (const editor of document.querySelectorAll('.editor, .terminal')) {
  const tabs = [...editor.querySelectorAll('[role=tab]')];
  const copy = editor.querySelector('.copy');
  let timer;
  function reset() {
    copy.classList.remove('done');
    copy.querySelector('span').textContent = 'Copy';
  }
  function select(active) {
    reset();
    for (const tab of tabs) {
      tab.setAttribute('aria-selected', String(tab === active));
      tab.tabIndex = tab === active ? 0 : -1;
      document.getElementById(tab.getAttribute('aria-controls')).hidden = tab !== active;
    }
  }
  tabs.forEach((tab, index) => {
    tab.onclick = () => select(tab);
    tab.onkeydown = event => {
      const next = { ArrowRight: index + 1, ArrowLeft: index - 1, Home: 0, End: tabs.length - 1 }[event.key];
      if (next === undefined) return;
      event.preventDefault();
      const target = tabs[(next + tabs.length) % tabs.length];
      target.focus();
      select(target);
    };
  });
  copy.onclick = async () => {
    const active = editor.querySelector('[role=tabpanel]:not([hidden])') ?? editor;
    const source = active.querySelector('pre code');
    const label = copy.querySelector('span');
    try {
      await navigator.clipboard.writeText(source.textContent);
      label.textContent = 'Copied';
    } catch {
      const range = document.createRange();
      range.selectNodeContents(source);
      getSelection().removeAllRanges();
      getSelection().addRange(range);
      label.textContent = 'Selected';
    }
    copy.classList.add('done');
    clearTimeout(timer);
    timer = setTimeout(reset, 1900);
  };
}
