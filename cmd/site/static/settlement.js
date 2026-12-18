document.querySelectorAll('.step-controls').forEach(controls => {
  const states = controls.closest('.settlement').querySelectorAll('.snapshot');
  const advance = controls.querySelector('[data-advance]');
  const back = controls.querySelector('[data-back]');
  const count = controls.querySelector('span');
  let step = 0;

  function show(index) {
    step = index;
    states.forEach((state, i) => {
      if (i === step) state.removeAttribute('aria-hidden');
      else state.setAttribute('aria-hidden', 'true');
    });
    advance.textContent = states[step].dataset.next;
    if (!step && document.activeElement === back) advance.focus();
    back.disabled = !step;
    count.textContent = `Step ${step + 1} of ${states.length}`;
  }

  advance.onclick = () => show((step + 1) % states.length);
  back.onclick = () => show(Math.max(0, step - 1));
  states[0].parentElement.classList.add('slides');
  show(0);
  controls.hidden = false;
});
