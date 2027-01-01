// The SVG's own heartbeat is the clock. Blood advances the tracers
// from the integral of its two beats, so skipped frames never lose distance.
(async () => {
  const bed = document.querySelector('.vessel-bed');
  const cells = document.querySelector('.tracers');
  const root = document.querySelector('.pulse-mark').shadowRoot;
  const ctx = cells.getContext('2d');
  const lines = bed.getContext('2d');
  if (!root || !ctx || !lines || !window.WebAssembly) return;
  const mark = root.querySelector('.heartbeat');
  const sheet = root.querySelector('link');
  const reduced = matchMedia('(prefers-reduced-motion: reduce)');
  const [result, source] = await Promise.all([
    WebAssembly.instantiateStreaming(fetch('/static/pulse.wasm')),
    fetch('/static/waves.svg?v=spin-1').then(r => r.text())
  ]);
  const point = result.instance.exports.pulse_eval;

  // Read the same keyframes as the Go and Rust hero. Each strand contains
  // two halves, two cubic Beziers per half. Never mount a second SVG clock.
  const svg = new DOMParser().parseFromString(source, 'image/svg+xml');
  const keys = [...svg.querySelectorAll('animate[attributeName="d"]')];
  const period = parseFloat(keys[0].getAttribute('dur')) * 1000;
  const frames = keys.map(key => key.getAttribute('values').split(';').map(path =>
    Float32Array.from(path.match(/-?\d+/g), Number)));
  const paths = frames.map(() => new Float32Array(28));
  const segments = [0, 6, 14, 20];
  let clock, frame, visible = false, width, height, count, dark;

  function strands(ms) {
    const phase = ms % period / period * (frames[0].length - 1);
    const k = Math.floor(phase), mix = phase - k;
    lines.clearRect(0, 0, width, height);
    for (let i = 0; i < paths.length; i++) {
      const p = paths[i], a = frames[i][k], b = frames[i][k + 1];
      for (let j = 0; j < p.length; j++) {
        p[j] = (a[j] + (b[j] - a[j]) * mix) * (j % 2 ? height/540 : width/1440);
      }
      lines.beginPath();
      for (const j of segments) {
        if (j === 0 || j === 14) lines.moveTo(p[j], p[j+1]);
        lines.bezierCurveTo(p[j+2], p[j+3], p[j+4], p[j+5], p[j+6], p[j+7]);
      }
      lines.stroke();
    }
  }

  // The integral of a smooth, compact velocity peak. Distance never runs
  // backwards. One unit per logo cycle and one tracer loop every eight cycles.
  function integral(t) {
    t = Math.min(1, Math.max(0, t));
    return t * t * (3 - 2 * t);
  }
  function draw() {
    const time = clock && !reduced.matches
      ? clock.currentTime / clock.effect.getTiming().duration
      : .12;
    strands(clock && !reduced.matches ? clock.currentTime : 0);
    const phase = time % 1;
    const a = (phase - .02) / .20;
    const b = (phase - .32) / .20;
    const intensity = Math.max(0, 4*a*(1-a), 2.4*b*(1-b));
    const travel = Math.floor(time) + .58*phase + .26*integral(a) + .16*integral(b);
    const tick = Math.floor((travel % 8) * 8192);
    ctx.clearRect(0, 0, width, height);
    ctx.globalCompositeOperation = dark ? 'lighter' : 'source-over';
    const scale = Math.min(1, height / 520 + .28) * (1 + .18*intensity);
    for (let i = 0; i < count; i++) {
      const packed = point(0x40000000 + i, tick);
      // Keep the lane for the lifetime of the cell, including crossings.
      // The low 12 bits of the Blood tracer are its progress, not screen x.
      const p = paths[i % paths.length], j = segments[(packed >>> 10) & 3];
      const t = (packed & 1023) / 1024, u = 1 - t;
      const c0 = u*u*u, c1 = 3*u*u*t, c2 = 3*u*t*t, c3 = t*t*t;
      const px = c0*p[j] + c1*p[j+2] + c2*p[j+4] + c3*p[j+6];
      const py = c0*p[j+1] + c1*p[j+3] + c2*p[j+5] + c3*p[j+7];
      const fade = Math.min(1, Math.max(0, (Math.abs(px/width - .5) - .035) * 5));
      if (!fade) continue;
      const depth = (packed >>> 24) / 255;
      const r = (.72 + 1.88 * depth**3) * scale;
      ctx.globalAlpha = fade * (.48 + .46*depth);
      ctx.drawImage(spark, px - 3*r, py - 3*r, 6*r, 6*r);
    }
    if (visible && clock && !document.hidden && !reduced.matches) frame = requestAnimationFrame(draw);
  }

  function sync() {
    cancelAnimationFrame(frame);
    clock = mark.getAnimations().find(a => a.animationName === 'heartbeat');
    if (visible && !document.hidden) draw();
  }

  const spark = document.createElement('canvas');
  spark.width = spark.height = 32;
  function fit() {
    width = bed.clientWidth;
    height = bed.clientHeight;
    if (!width || !height) return;
    dark = document.documentElement.dataset.theme === 'dark';
    const ratio = Math.min(devicePixelRatio, 2, Math.sqrt(2200000 / (width*height)));
    for (const c of [ctx, lines]) {
      c.canvas.width = Math.round(width*ratio);
      c.canvas.height = Math.round(height*ratio);
      c.setTransform(ratio, 0, 0, ratio, 0, 0);
    }
    const sprite = spark.getContext('2d');
    const glow = sprite.createRadialGradient(16,16,0,16,16,16);
    glow.addColorStop(0, dark ? '#fff1db' : '#b30826');
    glow.addColorStop(.23, dark ? '#ff5552' : '#df1435');
    glow.addColorStop(.36, dark ? '#ff264284' : '#ed274458');
    glow.addColorStop(1, '#ff243e00');
    sprite.fillStyle = glow;
    sprite.clearRect(0,0,32,32);
    sprite.fillRect(0,0,32,32);

    const compact = width <= 800;
    count = Math.round(Math.min(3000, width * (compact ? 1.10 : 1.55)));
    lines.lineWidth = compact ? .52 : .94;
    lines.strokeStyle = dark ? '#ff4e5a88' : '#f8303a72';
    sync();
  }
  new ResizeObserver(fit).observe(bed);
  new MutationObserver(fit).observe(document.documentElement, {attributes:true, attributeFilter:['data-theme']});
  new IntersectionObserver(([entry]) => {
    visible = entry.isIntersecting;
    sync();
  }).observe(bed);
  sheet.addEventListener('load', sync);
  mark.addEventListener('animationstart', sync);
  reduced.addEventListener('change', sync);
  document.addEventListener('visibilitychange', sync);
  fit();
})().catch(error => console.warn('Pulse renderer unavailable', error));
