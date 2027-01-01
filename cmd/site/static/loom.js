// The Blood module owns the curve. This adapter owns the browser clock and surface.
(async () => {
  const status = document.querySelector('#loom-status');
  const run = document.querySelector('#loom-run');
  let word, dot, module;
  try {
    const response = await fetch('/static/loom.wasm?v=solar-1');
    if (!response.ok) throw Error();
    module = await WebAssembly.compile(await response.arrayBuffer());
    const instance = new WebAssembly.Instance(module);
    word = instance.exports.loom_word;
    dot = instance.exports.loom_dot;
    if (!word || !dot) throw Error();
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
    'Solar eruptions sending ripples through a field of dots',
    'A rotating 3D Sun with luminous prominences. Drag or use the arrow keys to turn it.'
  ];
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  let playing = !reduced.matches, visible = false, last, timer, ms = Number(time.value);
  let scene = 0;
  const tools = document.querySelector('#solar-tools');
  const full = document.querySelector('#solar-full');
  const save = document.querySelector('#solar-save');
  const note = document.querySelector('#solar-note');
  const reset = document.querySelector('#solar-reset');
  let solar, turn = 0, drag;

  // One Wasm instance per map size. The export owns separate memory so that
  // building its atlas cannot invalidate the preview's ImageData view.
  function renderer(n) {
    const e = new WebAssembly.Instance(module).exports;
    e.__wasm_call_ctors();
    const length = n * n;
    const field = e.blood_alloc(12 * length, 16);
    const out = e.blood_alloc(4 * length, 16);
    if (!field || !out) throw Error();
    const pixels = new ImageData(new Uint8ClampedArray(e.memory.buffer, out, 4 * length), n, n);
    const layer = document.createElement('canvas');
    layer.width = layer.height = n;
    const surface = layer.getContext('2d');
    return {
      n,
      prepare(from, to) {
        if (e.loom_field(n, from, to, field, 3 * length) !== to) throw Error();
      },
      frame(clock, offset) {
        if (e.loom_sun(n, clock, offset, field, 3 * length, out, length) !== n) throw Error();
        surface.putImageData(pixels, 0, 0);
        return layer;
      }
    };
  }
  function drawSun() {
    const tide = scene === 3;
    const size = tide ? 21376 : canvas.height;
    const n = tide ? Math.max(96, Math.round(canvas.height * size / 51200)) : size;
    if (!solar || solar.n !== n) {
      solar = renderer(n);
      solar.prepare(0, n);
    }
    if (!tide) {
      ctx.resetTransform();
      ctx.fillStyle = '#000';
      ctx.fillRect(0, 0, canvas.width, canvas.height);
    }
    const x = ((tide ? 51200 * canvas.width / canvas.height : canvas.width) - size) / 2;
    ctx.drawImage(solar.frame(ms, tide ? 0 : turn), x, tide ? 12600 - size / 2 : 0, size, size);
  }
  function rotate(value) {
    turn = (Math.round(value) % 1000 + 1000) % 1000;
    reset.disabled = turn === 0;
    draw();
  }
  canvas.onpointerdown = event => {
    if (scene !== 4 || !event.isPrimary || event.button !== 0) return;
    canvas.setPointerCapture(event.pointerId);
    drag = {x:event.clientX, turn};
  };
  canvas.onpointermove = event => {
    if (!drag || !canvas.hasPointerCapture(event.pointerId)) return;
    rotate(drag.turn + 500 * (event.clientX - drag.x) / canvas.clientWidth);
  };
  canvas.onlostpointercapture = () => { drag = null; };
  canvas.onkeydown = event => {
    if (scene !== 4 || !['ArrowLeft','ArrowRight'].includes(event.key)) return;
    event.preventDefault();
    rotate(turn + (event.key === 'ArrowRight' ? 10 : -10));
  };
  reset.onclick = () => rotate(0);
  full.hidden = !document.fullscreenEnabled;
  full.onclick = () => canvas.requestFullscreen().catch(() => {
    status.textContent = 'Full screen is unavailable in this browser.';
  });
  save.onclick = async () => {
    const clock = Math.floor(ms), offset = turn;
    save.disabled = true;
    status.textContent = 'Rendering 3840 × 2160…';
    try {
      const hd = renderer(2160);
      for (let row = 0; row < hd.n; row += 24) {
        await new Promise(resolve => setTimeout(resolve, 0));
        hd.prepare(row, row + 24);
      }
      const output = document.createElement('canvas');
      output.width = 3840;
      output.height = 2160;
      const target = output.getContext('2d', {alpha:false});
      target.drawImage(hd.frame(clock, offset), 840, 0);
      const blob = await new Promise(resolve => output.toBlob(resolve, 'image/png'));
      const link = document.createElement('a');
      link.download = 'shanraq-sun-' + clock + '-' + offset + '-4k.png';
      link.href = URL.createObjectURL(blob);
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 30000);
      status.textContent = '';
    } catch {
      status.textContent = 'Could not create a 4K frame. Try again with more memory available.';
    } finally {
      save.disabled = false;
    }
  };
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
    for (let layer = scene === 3 ? 10 : 0; layer < 32; layer++) {
      const key = (scene << 24) | (layer << 16);
      if (scene === 3) {
        const radius = word(key | 254, ms) / 2;
        ctx.fillStyle = '#' + (word(key | 255, ms) >>> 0).toString(16).padStart(8, '0');
        ctx.beginPath();
        const aspect = canvas.width / canvas.height;
        const span = Math.round(400 * aspect);
        const intervals = Math.min(2048, Math.ceil(span / 4.3));
        for (let i = 0; i <= intervals; i++) {
          const v = dot(layer, i, intervals, span, ms), x = (v & 65535) * aspect, y = v >>> 16;
          ctx.moveTo(x + radius, y);
          ctx.arc(x, y, radius, 0, 2 * Math.PI);
        }
        ctx.fill();
        continue;
      }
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
    const scale = canvas.height / (400 * 128);
    ctx.setTransform(scale, 0, 0, scale, 0, 0);
    ctx.clearRect(0, 0, canvas.width / scale, 51200);
    ctx.lineCap = ctx.lineJoin = 'round';
    if (scene === 0) threads();
    else {
      if (scene >= 3) drawSun();
      if (scene < 4) paths();
    }
    time.value = Math.floor(ms);
    label.textContent = (ms / 1000).toFixed(2) + ' s';
  }
  function resize() {
    const width = Math.round(canvas.clientWidth * Math.min(devicePixelRatio, 2));
    if (!width) return;
    const height = scene === 3 ? Math.round(canvas.clientHeight * Math.min(devicePixelRatio, 2))
      : scene === 4 ? Math.min(720, Math.max(144, Math.round(width / 32) * 18)) : width;
    const target = scene === 4 ? height * 16 / 9 : width;
    if (canvas.width !== target || canvas.height !== height) {
      canvas.width = target;
      canvas.height = height;
    }
    draw();
  }
  function select(index) {
    scene = index;
    tabs.forEach((tab, i) => {
      tab.setAttribute('aria-selected', i === scene);
      tab.tabIndex = i === scene ? 0 : -1;
    });
    panel.setAttribute('aria-labelledby', tabs[scene].id);
    canvas.setAttribute('aria-label', descriptions[scene]);
    tools.hidden = note.hidden = scene !== 4;
    canvas.tabIndex = scene === 4 ? 0 : -1;
    time.max = scene >= 3 ? 180000 : 12000;
    if (ms > Number(time.max)) ms %= Number(time.max);
    resize();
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
    ms = (ms + now - (last ?? now)) % Number(time.max);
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
  new ResizeObserver(resize).observe(canvas);
  new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; schedule(); }).observe(canvas);
  document.addEventListener('visibilitychange', schedule);
  reduced.onchange = () => { if (reduced.matches) { playing = false; schedule(); } };
  play.onclick = () => { playing = !playing; schedule(); };
  time.oninput = () => { playing = false; ms = Number(time.value); schedule(); draw(); };
  time.disabled = play.disabled = false;
  schedule();
})();
