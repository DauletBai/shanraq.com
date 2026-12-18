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
  const pages = ['/', '/go', '/rust', '/rust/docs', '/rust/benchmarks', '/rust/studio', '/rust/store', '/rust/cli', '/examples/settlement', '/docs', '/examples', '/cli', '/benchmarks', '/store', '/studio', '/studio/desktop', '/studio/admin', '/studio/waitlist'];
  if (report && pages.includes(location.pathname) && !new URLSearchParams(location.search).has('go-get')) {
    const visible = () => {
      if (document.visibilityState !== 'visible' || document.prerendering) return;
      document.removeEventListener('visibilitychange', visible);
      post('/_view', {'X-Shanraq-Page': location.pathname}).catch(() => {});
    };
    document.addEventListener('visibilitychange', visible);
    visible();
  }

  const status = document.querySelector('#kits [role=status]');
  if (!status || !crypto.subtle) return;
  let busy = false;
  for (const link of document.querySelectorAll('[data-kit]')) {
    link.addEventListener('click', async event => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
      event.preventDefault();
      if (busy) return;
      busy = true;
      const name = link.dataset.kit;
      status.firstChild.textContent = 'Downloading and verifying ' + name + '… ';
      try {
        const res = await post('/_kit', {'X-Shanraq-Kit': name});
        if (res.status !== 200) throw Error();
        const bytes = await res.arrayBuffer();
        const hash = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
        if (Array.from(hash, n => n.toString(16).padStart(2, '0')).join('') !== link.dataset.sha) throw Error();
        const save = document.createElement('a');
        save.download = name;
        save.href = URL.createObjectURL(new Blob([bytes], {type: 'application/zip'}));
        save.click();
        setTimeout(() => URL.revokeObjectURL(save.href), 60000);
        status.firstChild.textContent = 'Verified ' + name + '. ';
        const receipt = res.headers.get('X-Shanraq-Receipt');
        if (receipt && report && event.isTrusted) post('/_received', {'X-Shanraq-Receipt': receipt}).catch(() => {});
      } catch {
        status.firstChild.textContent = 'The kit could not be verified. Try again or use GitHub. ';
      } finally {
        busy = false;
      }
    });
  }
})();
