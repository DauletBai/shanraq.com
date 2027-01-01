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
    WebAssembly.instantiateStreaming(fetch('/static/pulse.wasm?v=field-1')),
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

  // Blood owns the radius, following speed, attack, release and displacement.
  // Keep pointer coordinates in the viewport until the frame is drawn.
  const halo = document.createElement('div');
  halo.className = 'pulse-field';
  halo.setAttribute('aria-hidden', 'true');
  document.body.append(halo);
  let active = false, targetX = 0, targetY = 0, clientX = 0, clientY = 0;
  let response = 0, last = 0, radius, fieldX, fieldY, strength = 0;

  function wake() {
    if (!frame && !document.hidden && !reduced.matches) frame = requestAnimationFrame(draw);
  }
  function track(e) {
    if (!e.isPrimary || reduced.matches || document.hidden) return;
    targetX = e.clientX;
    targetY = e.clientY;
    active = true;
    wake();
  }
  function release() {
    active = false;
    if (response) wake();
  }
  function advance(now) {
    const dt = last ? Math.min(1023, Math.max(0, Math.round(now - last))) : 0;
    last = now;
    if (active) {
      const follow = (response & 255) ? point(0xc0000000, dt) / 65536 : 1;
      clientX += (targetX - clientX) * follow;
      clientY += (targetY - clientY) * follow;
    }
    response = point(0xf0000000 | response, (active ? 65536 : 0) | dt);
    const level = response & 255;
    strength = 0;
    if (visible && level) {
      const rect = bed.getBoundingClientRect();
      fieldX = clientX - rect.left;
      fieldY = clientY - rect.top;
      if (fieldY > -radius && fieldY < height + radius) strength = level;
    }
    if (!active && !level) response = last = 0;
    halo.style.opacity = level / 255;
    halo.style.transform = 'translate3d(' + (clientX-radius) + 'px,' + (clientY-radius) + 'px,0)';
    return active ? level < 255 || Math.hypot(targetX-clientX, targetY-clientY) > .1 : level > 0;
  }

  // Subdivide just the cubics near the cursor. Reuse the displaced points
  // for both canvases so even a cell in a tight bend stays on its strand.
  const steps = 128;
  const bends = paths.map(() => segments.map(() => new Float32Array((steps+1)*2)));
  const bent = new Uint8Array(paths.length);
  function bend(p, j, samples) {
    if (!strength || fieldX + radius <= p[j] || fieldX - radius >= p[j+6]) return false;
    if (fieldY + radius <= Math.min(p[j+1], p[j+3], p[j+5], p[j+7]) ||
        fieldY - radius >= Math.max(p[j+1], p[j+3], p[j+5], p[j+7])) return false;
    const unit = radius / 2048;
    for (let n = 0; n <= steps; n++) {
      const t = n / steps, u = 1-t;
      const c0 = u*u*u, c1 = 3*u*u*t, c2 = 3*u*t*t, c3 = t*t*t;
      let x = c0*p[j] + c1*p[j+2] + c2*p[j+4] + c3*p[j+6];
      let y = c0*p[j+1] + c1*p[j+3] + c2*p[j+5] + c3*p[j+7];
      const dx = x-fieldX, dy = y-fieldY;
      if (dx*dx + dy*dy < radius*radius) {
        const packed = (2048 + Math.round(dx/unit)) | ((2048 + Math.round(dy/unit)) << 16);
        const shift = point(0xea000000 | strength, packed);
        x += ((shift & 65535)-2048)*unit;
        y += ((shift >>> 16)-2048)*unit;
      }
      samples[2*n] = x;
      samples[2*n+1] = y;
    }
    return true;
  }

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
      bent[i] = 0;
      for (let s = 0; s < segments.length; s++) {
        const j = segments[s], samples = bends[i][s];
        if (bend(p, j, samples)) {
          bent[i] |= 1 << s;
          if (s % 2 === 0) lines.moveTo(samples[0], samples[1]);
          for (let n = 2; n < samples.length; n += 2) lines.lineTo(samples[n], samples[n+1]);
        } else {
          if (s % 2 === 0) lines.moveTo(p[j], p[j+1]);
          lines.bezierCurveTo(p[j+2], p[j+3], p[j+4], p[j+5], p[j+6], p[j+7]);
        }
      }
      lines.stroke();
    }
  }

  function draw(now) {
    frame = 0;
    if (document.hidden) return;
    const moving = (active || response) && advance(now);
    if (visible && width && height) render();
    if (moving || (visible && clock)) wake();
    if (!frame) last = 0;
  }
  function render() {
    const time = clock && !reduced.matches
      ? clock.currentTime / clock.effect.getTiming().duration
      : .12;
    strands(clock && !reduced.matches ? clock.currentTime : 0);
    const beat = point(0xeb000000, Math.round((time % 8) * 10000));
    const tick = beat & 65535, intensity = (beat >>> 16) / 255;
    ctx.clearRect(0, 0, width, height);
    ctx.globalCompositeOperation = dark ? 'lighter' : 'source-over';
    const scale = Math.min(1, height / 520 + .28) * (1 + .18*intensity);
    for (let i = 0; i < count; i++) {
      const packed = point(0x40000000 + i, tick);
      // Keep the lane for the lifetime of the cell, including crossings.
      // The low 12 bits of the Blood tracer are its progress, not screen x.
      const lane = i % paths.length, s = (packed >>> 10) & 3;
      const t = (packed & 1023) / 1024;
      let px, py;
      if (bent[lane] & (1 << s)) {
        const samples = bends[lane][s], n = Math.floor(t*steps), f = t*steps-n;
        px = samples[2*n]*(1-f) + samples[2*n+2]*f;
        py = samples[2*n+1]*(1-f) + samples[2*n+3]*f;
      } else {
        const p = paths[lane], j = segments[s], u = 1 - t;
        const c0 = u*u*u, c1 = 3*u*u*t, c2 = 3*u*t*t, c3 = t*t*t;
        px = c0*p[j] + c1*p[j+2] + c2*p[j+4] + c3*p[j+6];
        py = c0*p[j+1] + c1*p[j+3] + c2*p[j+5] + c3*p[j+7];
      }
      const fade = Math.min(1, Math.max(0, (Math.abs(px/width - .5) - .035) * 5));
      if (!fade) continue;
      const depth = (packed >>> 24) / 255;
      const r = (.72 + 1.88 * depth**3) * scale;
      ctx.globalAlpha = fade * (.48 + .46*depth);
      ctx.drawImage(spark, px - 3*r, py - 3*r, 6*r, 6*r);
    }
  }

  function sync() {
    cancelAnimationFrame(frame);
    clock = mark.getAnimations().find(a => a.animationName === 'heartbeat');
    if (document.hidden || reduced.matches) {
      active = false;
      response = strength = last = 0;
      halo.style.opacity = 0;
    }
    draw(performance.now());
  }

  const spark = document.createElement('canvas');
  spark.width = spark.height = 32;
  function fit() {
    width = bed.clientWidth;
    height = bed.clientHeight;
    if (!width || !height) return;
    radius = point(0xe9000000, width);
    halo.style.width = halo.style.height = 2*radius + 'px';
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
  for (const type of ['pointermove','pointerdown']) {
    window.addEventListener(type, track, {passive:true});
  }
  window.addEventListener('pointerout', e => { if (!e.relatedTarget) release(); });
  window.addEventListener('pointerup', e => { if (e.pointerType !== 'mouse') release(); });
  window.addEventListener('pointercancel', release);
  window.addEventListener('blur', release);
  fit();
})().catch(error => console.warn('Pulse renderer unavailable', error));
