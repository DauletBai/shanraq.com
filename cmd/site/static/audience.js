(() => {
  const post = (path, headers) => fetch(path, {
    method: 'POST', headers, mode: 'same-origin', referrerPolicy: 'same-origin', keepalive: true
  });
  if (location.pathname === '/privacy') {
    if (location.hash === '#exclude') {
      history.replaceState(null, '', '/privacy');
      document.querySelector('#exclude')?.requestSubmit();
    }
    return;
  }

  const report = !navigator.webdriver && navigator.doNotTrack !== '1' && !navigator.globalPrivacyControl;
  const pages = ['/', '/blood', '/blood/docs', '/examples/loom', '/blood/cli', '/blood/benchmarks', '/blood/studio', '/blood/store', '/go', '/rust', '/rust/docs', '/rust/benchmarks', '/rust/studio', '/rust/store', '/rust/cli', '/examples/settlement', '/docs', '/jethttp', '/examples', '/cli', '/benchmarks', '/store', '/studio', '/studio/desktop', '/studio/admin', '/studio/waitlist'];
  if (report && pages.includes(location.pathname) && !new URLSearchParams(location.search).has('go-get')) {
    const visible = () => {
      if (document.visibilityState !== 'visible' || document.prerendering) return;
      document.removeEventListener('visibilitychange', visible);
      post('/_view', {'X-Shanraq-Page': location.pathname}).catch(() => {});
    };
    document.addEventListener('visibilitychange', visible);
    visible();
  }
})();
