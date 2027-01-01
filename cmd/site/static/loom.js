// The Blood module owns the curve. This adapter owns the browser clock and surface.
(async () => {
  const status = document.querySelector('#loom-status');
  const run = document.querySelector('#loom-run');
  let word;
  try {
    const response = await fetch('/static/loom.wasm?v=gallery-1');
    if (!response.ok) throw Error();
    const {instance} = await WebAssembly.instantiate(await response.arrayBuffer());
    word = instance.exports.loom_word;
    if (!word) throw Error();
  } catch {
    status.textContent = 'Loom could not start. Check WebAssembly support or try the source download.';
    return;
  }
  status.textContent = '';
  if (run) {
    run.disabled = false;
    run.onclick = async () => {
      run.disabled = true;
      status.textContent = 'Measuring…';
      const samples = [];
      let checksum = 0;
      for (let batch = -3; batch < 31; batch++) {
        await new Promise(requestAnimationFrame);
        const start = performance.now();
        for (let frame = 0; frame < 60; frame++) {
          const ms = Math.floor(((batch + 3) * 60 + frame) * 1000 / 60);
          for (let c = 0; c < 4; c++)
            for (let i = 0; i < 192; i++)
              checksum = (checksum + word(c * 65536 + i, ms)) >>> 0;
        }
        if (batch >= 0) samples.push((performance.now() - start) / 60);
      }
      samples.sort((a, b) => a - b);
      status.textContent = 'Median ' + samples[15].toFixed(3) + ' ms/frame · p95 ' +
        samples[29].toFixed(3) + ' ms/frame · Checksum ' + checksum.toString(16);
      run.disabled = false;
    };
    return;
  }
  const canvas = document.querySelector('#loom');
  const ctx = canvas.getContext('2d');
  const play = document.querySelector('#loom-play');
  const time = document.querySelector('#loom-time');
  const label = document.querySelector('output[for="loom-time"]');
  const panel = document.querySelector('#loom-scene');
  const tabs = [...document.querySelectorAll('.loom-tabs [role=tab]')];
  const descriptions = [
    canvas.getAttribute('aria-label'),
    'Blue and turquoise loops twisting around a tilted ring',
    'Seven petals opening and closing in layers of violet and pink',
    'A striped orange sun floating above rolling waves'
  ];
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  let playing = !reduced.matches, visible = false, last, timer, ms = Number(time.value);
  let scene = 0;
  function threads() {
    for (let i = 0; i < 192; i++) {
      const a = word(i, ms), b = word(i + 65536, ms);
      ctx.lineWidth = word(i + 131072, ms);
      ctx.strokeStyle = '#' + (word(i + 196608, ms) >>> 0).toString(16).padStart(8, '0');
      ctx.beginPath();
      ctx.moveTo(a & 65535, a >>> 16);
      ctx.lineTo(b & 65535, b >>> 16);
      ctx.stroke();
    }
  }
  function paths() {
    for (let layer = 0; layer < 32; layer++) {
      const key = (scene << 24) | (layer << 16);
      ctx.lineWidth = word(key | 254, ms);
      ctx.strokeStyle = '#' + (word(key | 255, ms) >>> 0).toString(16).padStart(8, '0');
      ctx.beginPath();
      for (let i = 0; i <= 192; i++) {
        const v = word(key | i, ms);
        if (i === 0) ctx.moveTo(v & 65535, v >>> 16);
        else ctx.lineTo(v & 65535, v >>> 16);
      }
      ctx.stroke();
    }
  }
  function draw() {
    const scale = canvas.width / (400 * 128);
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, 51200, 51200);
    ctx.lineCap = ctx.lineJoin = 'round';
    if (scene === 0) threads();
    else paths();
    time.value = Math.floor(ms);
    label.textContent = (ms / 1000).toFixed(2) + ' s';
  }
  function select(index) {
    scene = index;
    tabs.forEach((tab, i) => {
      tab.setAttribute('aria-selected', i === scene);
      tab.tabIndex = i === scene ? 0 : -1;
    });
    panel.setAttribute('aria-labelledby', tabs[scene].id);
    canvas.setAttribute('aria-label', descriptions[scene]);
    draw();
  }
  function fromHash() {
    select(Math.max(0, tabs.findIndex(tab => '#' + tab.id === location.hash)));
  }
  tabs.forEach((tab, i) => {
    tab.disabled = false;
    tab.onclick = () => {
      select(i);
      history.replaceState(history.state, '', '#' + tab.id);
    };
    tab.onkeydown = e => {
      const next = {ArrowRight:i+1, ArrowLeft:i-1, Home:0, End:tabs.length-1}[e.key];
      if (next === undefined) return;
      e.preventDefault();
      const target = tabs[(next + tabs.length) % tabs.length];
      target.focus();
      target.click();
    };
  });
  window.addEventListener('hashchange', fromHash);
  fromHash();
  function tick(now) {
    ms = (ms + now - (last ?? now)) % 12000;
    last = now;
    draw();
    timer = requestAnimationFrame(tick);
  }
  function schedule() {
    cancelAnimationFrame(timer);
    last = undefined;
    play.textContent = playing ? 'Pause' : 'Play';
    if (playing && visible && !document.hidden) timer = requestAnimationFrame(tick);
  }
  new ResizeObserver(() => {
    canvas.width = canvas.height = Math.round(canvas.clientWidth * Math.min(devicePixelRatio, 2));
    draw();
  }).observe(canvas);
  new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; schedule(); }).observe(canvas);
  document.addEventListener('visibilitychange', schedule);
  reduced.onchange = () => { if (reduced.matches) { playing = false; schedule(); } };
  play.onclick = () => { playing = !playing; schedule(); };
  time.oninput = () => { playing = false; ms = Number(time.value); schedule(); draw(); };
  time.disabled = play.disabled = false;
  schedule();
})();
