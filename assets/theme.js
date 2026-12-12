(() => {
  const root = document.documentElement;
  const key = 'shanraq-theme';
  const media = matchMedia('(prefers-color-scheme: dark)');
  let choice;
  try { choice = localStorage.getItem(key); } catch {}
  const update = () => {
    const dark = choice === 'dark' || (choice !== 'light' && media.matches);
    root.dataset.theme = dark ? 'dark' : 'light';
    document.querySelectorAll('[data-toggle-theme]').forEach(button => {
      button.title = dark ? 'Switch to light theme' : 'Switch to dark theme';
      button.setAttribute('aria-label', button.title);
    });
  };
  update();
  document.addEventListener('DOMContentLoaded', update);
  document.addEventListener('click', event => {
    if (!event.target.closest('[data-toggle-theme]')) return;
    choice = root.dataset.theme === 'dark' ? 'light' : 'dark';
    try { localStorage.setItem(key, choice); } catch {}
    update();
  });
  media.addEventListener('change', update);
  window.addEventListener('storage', event => {
    if (event.key === key) { choice = event.newValue; update(); }
  });
})();
