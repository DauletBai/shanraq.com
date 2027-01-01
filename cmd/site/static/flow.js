// The SVG's own heartbeat is the clock. Blood evaluates vessels and tracers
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
  const result = await WebAssembly.instantiateStreaming(fetch('/static/pulse.wasm'));
  const point = result.instance.exports.pulse_eval;
  const x = new Float32Array(4096);
  let clock, frame, visible = false, width, height, stride, count, dark;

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
      const px = x[packed & 4095];
      if (width > 800 && Math.abs(px - width/2) < Math.min(360, width*.25)) continue;
      const py = height/2 + (((packed >>> 12) & 4095) - 1730) * stride;
      const depth = (packed >>> 24) / 255;
      const r = (.72 + 1.88 * depth**3) * scale;
      ctx.globalAlpha = .48 + .46*depth;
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
    stride = height * .92 / 3200;
    count = Math.round(Math.min(3600, width * (compact ? 1.48 : 2.05)));
    // Project each half towards its side of the headline. On small screens
    // the whole vessel is visible in a separate strip below the actions.
    for (let i = 0; i < x.length; i++) {
      const u = i / 2048 - 1;
      const spread = compact ? 0 : .41 * (Math.tanh(u * 9) - u);
      x[i] = width * (.5 + .52 * (u + spread));
    }
    // The strands are stationary. Rasterize only when size or theme changes.
    for (let lane = 0; lane < 256; lane += compact ? 5 : 3) {
      const key = 65536 + (lane << 12);
      lines.beginPath();
      for (let j = 0; j < 4096; j += 16) {
        lines.lineTo(x[j], height/2 + (point(key+j, 7200) - 1730) * stride);
      }
      lines.lineWidth = compact ? .52 : .78;
      lines.strokeStyle = dark ? '#ff405559' : '#dc163244';
      lines.stroke();
      if (lane % 4 === 0) {
        lines.lineWidth = compact ? 4 : 11;
        lines.strokeStyle = dark ? '#ff193416' : '#ff253309';
        lines.stroke();
      }
    }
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
