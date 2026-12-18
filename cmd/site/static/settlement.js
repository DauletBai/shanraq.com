(() => {
  const states = document.querySelectorAll('.snapshot');
  const controls = document.querySelector('.step-controls');
  const advance = document.getElementById('advance');
  const back = document.getElementById('back');
  const labels = ['Settle PAY-001', 'Replay PAY-001', 'Try KZT 900.00', 'Start again'];
  let step = 0;

  function show(index) {
    step = index;
    states.forEach((state, i) => { state.hidden = i !== step; });
    advance.textContent = labels[step];
    if (!step && document.activeElement === back) advance.focus();
    back.disabled = !step;
    document.getElementById('step-count').textContent = `Step ${step + 1} of ${states.length}`;
  }

  advance.onclick = () => show((step + 1) % states.length);
  back.onclick = () => show(Math.max(0, step - 1));
  show(0);
  controls.hidden = false;
})();
