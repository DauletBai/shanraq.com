(() => {
  const version = document.currentScript.dataset.version;
  async function poll() {
    try {
      const response = await fetch('/__shnrq/version', {cache: 'no-store'});
      if (response.ok && await response.text() !== version) {
        location.reload();
        return;
      }
    } catch {
      // The development server may be restarting.
    }
    setTimeout(poll, document.hidden ? 3000 : 800);
  }
  setTimeout(poll, 500);
})();
