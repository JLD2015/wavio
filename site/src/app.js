// The landing page's behaviour: no framework, no third-party code, and the
// page reads without it. Everything here is one idea played out: the wave is
// your agents, the dot is you.
{
  const root = document.documentElement;
  const $ = (s, el = document) => el.querySelector(s);
  const $$ = (s, el = document) => [...el.querySelectorAll(s)];
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  root.classList.add('js');
  if (!still) root.classList.add('live');

  const clamp = (x, a = 0, b = 1) => Math.min(b, Math.max(a, x));
  const span = (x, a, b) => clamp((x - a) / (b - a));
  const ease = (t) => t * t * (3 - 2 * t);
  const mix = (a, b, t) => a + (b - a) * t;
  const TAU = Math.PI * 2;
  const INK = '#0b0b0f', RED = '#d70015', BLUE = '#007aff';

  // Every agent speaks in a wave of its own (x in wavelengths).
  const VOICES = {
    Otto: (x) => Math.sin(TAU * x),
    Juno: (x) => Math.sin(TAU * x) * (0.62 + 0.38 * Math.sin(TAU * x / 3.1)),
    Wren: (x) => 0.72 * Math.sin(TAU * x) + 0.36 * Math.sin(TAU * x * 1.94 + 1),
  };

  // A canvas as large as its box, sharp on every screen, drawn only in view.
  function canvas(el, draw) {
    const g = el.getContext('2d');
    const c = { el, g, w: 0, h: 0, seen: false, draw };
    const size = () => {
      const k = Math.min(devicePixelRatio || 1, 2);
      c.w = el.clientWidth; c.h = el.clientHeight;
      el.width = Math.round(c.w * k); el.height = Math.round(c.h * k);
      g.setTransform(k, 0, 0, k, 0, 0);
      g.lineCap = g.lineJoin = 'round';
      c.resized && c.resized();
      draw(c, performance.now());
    };
    new ResizeObserver(size).observe(el);
    new IntersectionObserver(([e]) => { c.seen = e.isIntersecting; }).observe(el);
    canvases.push(c);
    return c;
  }
  const canvases = [];
  const stroke = (g, pts, width, color, alpha = 1) => {
    g.beginPath();
    for (let i = 0; i < pts.length; i += 2) i ? g.lineTo(pts[i], pts[i + 1]) : g.moveTo(pts[0], pts[1]);
    g.lineWidth = width; g.strokeStyle = color; g.globalAlpha = alpha; g.stroke(); g.globalAlpha = 1;
  };

  // ---- The hero: five questions, one dot ----
  const hero = $('.hero'), you = $('#you'), asking = $('#asking');
  const ASKS = [
    { who: 'Otto', text: 'Pay Northgrid Energy $18,420.55?', do: 'approve', done: 'Approved.' },
    { who: 'Juno', text: 'Restart the database now?', do: 'say yes', done: 'Restarting.' },
    { who: 'Wren', text: 'Order a battery for the front-door sensor?', do: 'order it', done: 'Ordered.' },
    { who: 'Otto', text: 'Offer $1,850 rent for Unit 4?', do: 'offer it', done: 'Offered.' },
    { who: 'Juno', text: 'fernhill.example is down. Roll back?', do: 'roll it back', done: 'Rolling back.', urgent: true },
  ];
  const LEFT = ['', 'One more.', 'Two more.', 'Three more.', 'Four more.'];
  let turn = 0, busy = false, bead = null;
  const strands = ASKS.map((a, i) => ({ ...a, loud: i ? 0 : 1, amp: 1, at: i }));
  const pointer = { x: -1e4, y: 0, on: 0 };
  hero.addEventListener('pointermove', (e) => { const r = hero.getBoundingClientRect(); pointer.x = e.clientX - r.left; pointer.y = e.clientY - r.top; pointer.to = 1; });
  hero.addEventListener('pointerleave', () => { pointer.to = 0; });

  let geo = null;
  function measure() {
    const r = hero.getBoundingClientRect(), d = you.getBoundingClientRect(), a = $('.l1').getBoundingClientRect(), b = $('.l2').getBoundingClientRect();
    const fs = parseFloat(getComputedStyle($('.hero h1')).fontSize);
    // The free band between the two lines: from one baseline to the other's ascenders.
    const top = a.bottom - r.top - fs * 0.1, bottom = b.top - r.top + fs * 0.08;
    geo = { x: d.left - r.left + d.width / 2, y: d.top - r.top + d.height / 2, r: d.width / 2, fs, mid: (top + bottom) / 2, gap: Math.max(24, bottom - top) };
  }
  // The way of every question: along the band, then down into the dot.
  function way(t, off) {
    const { x, y, mid } = geo, x1 = x * 0.72, y0 = mid + off * (1 - ease(span(t, 0.45, 0.8)));
    const cut = 0.74;
    if (t < cut) return [mix(-30, x1, t / cut), y0, 0, -1];
    const u = (t - cut) / (1 - cut), v = 1 - u, cx = x, cy = y0;
    const px = v * v * x1 + 2 * u * v * cx + u * u * x, py = v * v * y0 + 2 * u * v * cy + u * u * y;
    const dx = 2 * v * (cx - x1) + 2 * u * (x - cx), dy = 2 * v * (cy - y0) + 2 * u * (y - cy), l = Math.hypot(dx, dy) || 1;
    return [px, py, dy / l, -dx / l];
  }
  const heroCanvas = canvas($('#hero-wave'), (c, now) => {
    if (!geo) measure();
    const { g, w, h } = c;
    g.clearRect(0, 0, w, h);
    pointer.on = mix(pointer.on, pointer.to || 0, 0.08);
    const heavy = geo.fs * 0.115, reach = Math.min(geo.gap * 0.32, geo.fs * 0.34);
    const order = [...strands].sort((a, b) => a.loud - b.loud);
    for (const s of order) {
      const wait = s.at - turn;
      s.loud = mix(s.loud, wait === 0 && !busy ? 1 : 0, still ? 1 : 0.07);
      s.amp = mix(s.amp, s.answered ? 0 : 1, still ? 1 : 0.055);
      if (s.answered && s.amp < 0.01 && s.loud < 0.02 && s.at !== ASKS.length - 1) continue;
      const lone = turn >= ASKS.length && s.at === ASKS.length - 1;
      const off = (s.at - 2) * geo.gap * 0.13 * (1 - s.loud) * s.amp;
      const length = geo.fs * mix(0.66, 0.92, s.loud) * (s.urgent ? 0.72 : 1);
      const run = still ? 0.3 : now / 1000 * (s.urgent && s.loud > 0.3 ? 1.05 : 0.34) * (1 + s.at * 0.07);
      const pts = [];
      for (let i = 0; i <= 460; i++) {
        const t = i / 460, [x, y, nx, ny] = way(t, off);
        const pluck = 1 + pointer.on * 0.7 * Math.exp(-(((x - pointer.x) / (geo.fs * 0.8)) ** 2));
        const a = reach * s.amp * mix(0.62, 1, s.loud) * ease(span(1 - t, 0.02, 0.36)) * pluck;
        const v = VOICES[s.who](t * w * 1.12 / length - run) * a;
        pts.push(x + nx * v, y + ny * v);
      }
      stroke(g, pts, mix(1.6, heavy, s.loud) , s.urgent && s.loud > 0.4 ? RED : INK, lone ? 1 : mix(0.3, 1, s.loud) * (s.answered ? Math.max(s.loud, s.amp) : 1));
    }
    // An answer runs back up the wave to whoever asked.
    if (bead) {
      const t = 1 - ease(span(now, bead.from, bead.from + 850));
      const [x, y] = way(t, 0);
      g.beginPath(); g.arc(x, y, geo.r * mix(0.7, 1, t), 0, TAU); g.fillStyle = BLUE; g.fill();
      if (t <= 0) bead = null;
    }
  });
  heroCanvas.resized = measure;
  document.fonts && document.fonts.ready.then(() => { measure(); heroCanvas.draw(heroCanvas, performance.now()); });

  function say(who, what, how, urgent) {
    asking.classList.add('swap');
    setTimeout(() => {
      $('#ask-who').textContent = who; $('#ask-text').textContent = what; $('#ask-how').textContent = how;
      asking.classList.toggle('urgent', !!urgent);
      asking.classList.remove('swap');
    }, still ? 0 : 260);
  }
  const ask = () => { const a = ASKS[turn]; say(a.who + ' asks', a.text, 'Press the blue dot to ' + a.do, a.urgent); };
  you.addEventListener('click', () => {
    if (busy) return;
    if (turn >= ASKS.length) {
      turn = 0; delete hero.dataset.done;
      for (const s of strands) s.answered = false;
      return ask();
    }
    const a = ASKS[turn], s = strands[turn];
    busy = true; s.answered = true;
    if (!still) bead = { from: performance.now() };
    if (navigator.vibrate) navigator.vibrate(8);
    const left = ASKS.length - turn - 1;
    say(a.who + ' has your answer', a.done, left ? LEFT[left] : ' ', false);
    setTimeout(() => {
      turn++; busy = false;
      if (left) ask();
      else { hero.dataset.done = ''; say('Nobody needs you', 'All quiet.', 'Press the dot to hear them again'); }
      if (still) heroCanvas.draw(heroCanvas, 0);
    }, still ? 900 : 1500);
    if (still) heroCanvas.draw(heroCanvas, 0);
  });

  // ---- The app's story, told by scrolling ----
  const story = $('#story'), steps = $$('.steps article');
  const scr = $('.scr'), S = Object.fromEntries(['list', 'ask', 'long', 'dock', 'signed', 'next', 'quiet', 'lock', 'bar'].map((k) => [k, $('.s-' + k)]));
  const show = (el, on, transform = '', opacity = 1) => { el.style.visibility = on ? 'visible' : 'hidden'; el.style.transform = transform; el.style.opacity = opacity; };
  const through = (el) => { const r = el.getBoundingClientRect(); return { p: -r.top / (r.height - innerHeight), near: r.top < innerHeight && r.bottom > 0 }; };
  // One caption at a time, each leaving before the next arrives.
  function captions(list, at) {
    list.forEach((el, i) => {
      const d = at - i, o = (i ? ease(span(d, -0.06, 0.1)) : 1) * (i < list.length - 1 ? 1 - ease(span(d, 0.86, 0.98)) : 1);
      el.style.opacity = o; el.style.visibility = o > 0.01 ? 'visible' : 'hidden';
      el.style.transform = `translateY(${(i ? 1 - ease(span(d, -0.06, 0.12)) : 0) * 34 - (i < list.length - 1 ? ease(span(d, 0.84, 1)) : 0) * 34}px)`;
    });
  }
  function tellStory() {
    const { p, near } = through(story);
    if (!near) return;
    const at = clamp(p) * 6;                       // six captions, one unit each
    captions(steps, at);
    const lift = ease(span(at, 0.42, 0.78)), open = ease(span(at, 0.98, 1.2));
    show(S.lock, lift < 1, `translateY(${-lift * 100}%)`);
    show(S.list, open < 1, `translateX(${-open * 26}%)`);
    const H = scr.clientHeight, over = S.long.clientHeight - H + S.dock.clientHeight * 0.96;
    const read = ease(span(at, 1.35, 1.85)) * 0.4 + ease(span(at, 2.05, 2.45)) * 0.6;
    const sent = span(at, 3.42, 3.5), up = ease(span(at, 4, 4.22)), hush = ease(span(at, 5, 5.14));
    show(S.ask, open > 0 && sent < 1, `translateX(${(1 - open) * 100}%)`);
    S.long.style.transform = `translateY(${-read * over}px)`;
    const press = Math.sin(Math.PI * span(at, 3.24, 3.42));
    S.dock.style.transform = `scale(${1 - press * 0.05})`;
    show(S.signed, sent > 0 && up < 1, '', sent);
    show(S.next, up > 0 && hush < 1, `translateY(${(1 - up) * 100}%)`);
    show(S.quiet, hush > 0, '', hush);
    S.bar.classList.toggle('light', lift < 0.95);
  }

  // ---- The night: a line, and what lands on it ----
  const hours = $('#hours'), sky = $('#sky'), clock = $('#clock'), tell = $$('.tell p');
  const START = 23 * 60, WAKE = 252, END = 480;    // minutes after 23:00
  const HELD = [[37, 'Otto'], [112, 'Juno'], [155, 'Wren'], [347, 'Otto']];
  let night = 0;
  const minutes = (p) => p < 0.42 ? span(p, 0, 0.42) * WAKE : p < 0.62 ? WAKE + span(p, 0.42, 0.62) * 5 : WAKE + 5 + span(p, 0.62, 0.86) * (END - WAKE - 5);
  const nightCanvas = canvas($('#night-wave'), (c, now) => {
    const { g, w, h } = c, p = still ? 1 : night, m = minutes(p), base = h * (still ? 0.45 : 0.655);
    g.clearRect(0, 0, w, h);
    const tall = still ? h * 2.4 : h, alarm = still ? 0 : ease(span(p, 0.415, 0.44)) * (1 - ease(span(p, 0.58, 0.625)));
    const X = (min) => mix(w * 0.05, w * 0.95, min / END), pts = [];
    const thick = mix(Math.max(3, tall * 0.006), Math.min(h * 0.045, w * 0.05), alarm), room = Math.max(w < 700 ? 15 : 26, w * 0.026);
    for (let i = 0; i <= 420; i++) {
      const x = -20 + (w + 40) * i / 420;
      let y = 0;
      for (const [at, who] of HELD) {
        const d = (x - X(at)) / room, born = ease(span(m, at - 3, at + 14)) * (1 - alarm);
        if (born && Math.abs(d) < 3) y += VOICES[who](d * 0.95 + 0.1) * Math.exp(-d * d * 0.9) * born * tall * 0.05;
      }
      y += alarm * VOICES.Juno(x / Math.min(330, w * 0.42) - now / 640) * h * 0.085;
      pts.push(x, base + y);
    }
    stroke(g, pts, thick, '#fff');
    g.font = `600 ${Math.max(13, Math.min(17, w * 0.013))}px "Inter var", sans-serif`; g.textAlign = 'center'; g.fillStyle = '#a9a9b2';
    for (const [at, who] of HELD) {
      const born = ease(span(m, at + 4, at + 16)) * (1 - alarm);
      if (!born) continue;
      g.globalAlpha = born;
      // On a narrow screen two of them stand close: the second one steps down.
      g.fillText(who + (w > 700 ? ', held' : ''), X(at), base + tall * 0.1 + (w < 700 && at === 155 ? 20 : 0));
      g.globalAlpha = 1;
    }
    // You, asleep, somewhere along the night.
    const r = Math.max(9, tall * 0.014) * mix(1, 2.6, alarm);
    g.beginPath(); g.arc(X(m), base + alarm * VOICES.Juno(X(m) / Math.min(330, w * 0.42) - now / 640) * h * 0.085, r, 0, TAU); g.fillStyle = BLUE; g.fill();
    if (alarm) { g.lineWidth = r * 0.28; g.strokeStyle = '#fff'; g.stroke(); }
  });
  function passNight() {
    const { p, near } = through(hours);
    if (!near) return;
    night = clamp(p);
    const m = Math.round(START + minutes(night)) % 1440;
    const text = String(Math.floor(m / 60)).padStart(2, '0') + ':' + String(m % 60).padStart(2, '0');
    if (clock.textContent !== text) clock.textContent = text;
    sky.classList.toggle('red', night > 0.42 && night < 0.61);
    captions(tell, night < 0.12 ? night / 0.12 : night < 0.42 ? 1 + (night - 0.12) / 0.3 : night < 0.61 ? 2 + (night - 0.42) / 0.19 : night < 0.8 ? 3 + (night - 0.61) / 0.19 : 4 + (night - 0.8) / 0.2);
  }

  // ---- Sign the slip, then change it: its digest, drawn as a wave ----
  const slip = $('#slip'), verdict = $('#verdict'), signBtn = $('#sign-btn'), label = $('span', signBtn), amount = slip.elements.amount;
  const FIELDS = ['amount', 'from', 'reference', 'to'];
  const paths = { now: $('.finger .now'), signed: $('.finger .signed') };
  paths.signed.setAttribute('pathLength', '1');
  let signed = null, before = '';
  const words = () => JSON.stringify(Object.fromEntries(FIELDS.map((k) => [k, slip.elements[k].value])));
  async function digest(text) {
    const bytes = new TextEncoder().encode(text);
    if (window.crypto && crypto.subtle) return new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
    let n = 2166136261;                            // no secure context: a plain hash still shows the idea
    for (const b of bytes) n = Math.imul(n ^ b, 16777619) >>> 0;
    return Uint8Array.from({ length: 32 }, (_, i) => (n = Math.imul(n ^ (n >>> 13) ^ i, 16777619) >>> 0) >>> 24);
  }
  const draw = (bytes) => {
    const xs = (i) => (4 + 632 * i / 33).toFixed(1), ys = (i) => (i < 1 || i > 32 ? 48 : 48 + (i % 2 ? -1 : 1) * (5 + bytes[i - 1] / 255 * 38)).toFixed(1);
    let d = `M${xs(0)} 48`;
    for (let i = 1; i <= 33; i++) { const mid = ((+xs(i - 1) + +xs(i)) / 2).toFixed(1); d += `C${mid} ${ys(i - 1)} ${mid} ${ys(i)} ${xs(i)} ${ys(i)}`; }
    return d;
  };
  async function check() {
    const text = words(), d = draw(await digest(text));
    if (text !== words()) return;                  // typed on while this was worked out
    paths.now.setAttribute('d', d);
    if (!signed) return;
    const fits = text === signed.text;
    slip.dataset.state = fits ? 'signed' : 'broken';
    verdict.textContent = fits ? 'Signed. Your agent can prove this yes is yours, and what it was for.' : 'Refused. This is not the slip you signed, so nothing is paid.';
    label.textContent = fits ? 'Now change one digit' : 'Put it back';
  }
  slip.addEventListener('input', check);
  slip.addEventListener('submit', async (e) => {
    e.preventDefault();
    if (!signed) {
      signed = { text: words() };
      paths.signed.setAttribute('d', draw(await digest(signed.text)));
      before = amount.value;
      $('svg', signBtn).setAttribute('hidden', ''); $('svg', signBtn).style.display = 'none';
    } else if (slip.dataset.state === 'signed') {
      before = amount.value;
      amount.value = /\d/.test(before) ? before.replace(/\d(?=\D*$)/, (n) => (+n + 1) % 10) : before + '1';
    } else {
      const was = JSON.parse(signed.text);
      for (const k of FIELDS) slip.elements[k].value = was[k];
    }
    check();
  });
  check();

  // ---- Any agent, any server, any app ----
  const chainCanvas = canvas($('#chain-wave'), (c, now) => {
    const { g, w, h } = c, y0 = h * 0.5, pts = [], gut = parseFloat(getComputedStyle($('.chain')).paddingLeft) || 0;
    const end = w - Math.max(26, w * 0.05), r = Math.max(14, h * 0.13);
    g.clearRect(0, 0, w, h);
    for (let i = 0; i <= 300; i++) {
      const t = i / 300, x = mix(-20, end, t), run = still ? 0 : now / 1000 * 0.45;
      const u = x / Math.max(90, h * 0.8) - run;
      // Three agents speak at once; the server makes one line of it.
      const many = VOICES.Otto(u) * 0.5 + VOICES.Wren(u * 1.7) * 0.6, one = VOICES.Otto(u);
      pts.push(x, y0 + mix(many, one, ease(span(t, 0.36, 0.56))) * h * 0.27 * ease(span(1 - t, 0.02, 0.2)));
    }
    stroke(g, pts, Math.max(8, h * 0.085), INK);
    g.beginPath(); g.arc(w / 2, y0, r * 1.25, 0, TAU); g.fillStyle = INK; g.fill();
    g.beginPath(); g.arc(end, y0, r, 0, TAU); g.fillStyle = BLUE; g.fill();
  });

  // ---- The rider: you, from full stop to full stop ----
  const rider = $('#rider'), nav = $('#nav'), last = $('#last'), finale = $('#finale'), finB = $('#fin-b');
  const stops = $$('.stop:not(.plain)');
  if (still) { stops.forEach((s) => s.classList.add('docked')); }
  let lastY = scrollY;
  function ride() {
    const vh = innerHeight, vw = root.clientWidth;
    const f = through(finale);
    // The last full stop grows until it is the page.
    const l = last.getBoundingClientRect(), grow = ease(span(f.p, 0.12, 0.86)), lx = l.left + l.width / 2, box = finB.getBoundingClientRect(), ly = l.top + l.height / 2 - box.top;
    if (f.near) finB.style.clipPath = f.p >= 0.86 ? 'none' : `circle(${mix(l.width / 2, Math.hypot(vw, vh) * 1.02, grow * grow)}px at ${lx}px ${ly}px)`;
    finB.style.visibility = f.p > 0.1 ? 'visible' : 'hidden';

    let best = null, w = 0;
    const d = you.getBoundingClientRect(), wy = ease(span(d.top, vh * 0.12, vh * 0.5));
    if (wy > 0) { best = { r: d, el: you }; w = wy; }
    for (const s of stops) {
      const r = s.getBoundingClientRect();
      const v = s === last ? ease(span(vh * 1.02 - r.top, 0, vh * 0.3)) : ease(span(vh * 0.98 - r.top, 0, vh * 0.34)) * ease(span(r.top, -vh * 0.04, vh * 0.24));
      const on = v > 0.995;
      s.classList.toggle('docked', on);
      if (v > w) { w = v; best = { r, el: s }; }
    }
    you.classList.toggle('gone', wy < 0.995);
    if (w > 0.995 || (w < 0.01 && through(hours).near && hours.getBoundingClientRect().top < vh * 0.4 && hours.getBoundingClientRect().bottom > vh * 0.6)) { rider.style.visibility = 'hidden'; return; }
    const railX = vw - 13, railY = mix(vh * 0.14, vh * 0.9, clamp(scrollY / (root.scrollHeight - vh)));
    let x = railX, y = railY, size = 11;
    if (best) { const { r } = best; x = mix(railX, r.left + r.width / 2, w); y = mix(railY, r.top + r.height / 2, w ** 1.6); size = mix(11, r.width, w); }
    rider.style.visibility = 'visible';
    rider.style.transform = `translate(${x}px, ${y}px) scale(${size / 100})`;
  }

  function dress() {
    const y = scrollY;
    nav.classList.toggle('away', y > 120 && y > lastY + 2 ? true : y < lastY - 2 || y <= 120 ? false : nav.classList.contains('away'));
    lastY = y;
    const under = (el) => { const r = el.getBoundingClientRect(); return r.top <= 40 && r.bottom > 40; };
    nav.classList.toggle('red', sky.classList.contains('red') && under(hours));
    nav.classList.toggle('dark', under($('#calm')));
    nav.classList.toggle('blue', under(finale) && (still || through(finale).p > 0.6));
  }

  function frame() {
    if (!still) { tellStory(); passNight(); ride(); }
    dress();
  }
  let asked = false;
  const soon = () => { if (!asked) { asked = true; requestAnimationFrame(() => { asked = false; frame(); }); } };
  addEventListener('scroll', soon, { passive: true });
  addEventListener('resize', () => { measure(); soon(); });
  if (!still) (function loop(now) {
    for (const c of canvases) if (c.seen) c.draw(c, now);
    requestAnimationFrame(loop);
  })(performance.now());
  frame();
  // A link in the last scene is reachable by keyboard before the scene is.
  finB.addEventListener('focusin', () => { if (!still && through(finale).p < 0.86) scrollTo({ top: root.scrollHeight, behavior: 'instant' }); });

  // ---- The code: three tabs ----
  const tabs = $$('#code [role="tab"]');
  const pick = (t, focus) => tabs.forEach((x) => {
    const on = x === t;
    x.setAttribute('aria-selected', on); x.tabIndex = on ? 0 : -1;
    document.getElementById(x.getAttribute('aria-controls')).hidden = !on;
    if (on && focus) x.focus();
  });
  tabs.forEach((t, i) => {
    t.addEventListener('click', () => pick(t));
    t.addEventListener('keydown', (e) => {
      const to = { ArrowRight: i + 1, ArrowLeft: i - 1, Home: 0, End: tabs.length - 1 }[e.key];
      if (to !== undefined) { e.preventDefault(); pick(tabs[(to + tabs.length) % tabs.length], true); }
    });
  });
  if (tabs.length) pick(tabs[0]);

  $$('[data-copy]').forEach((b) => b.addEventListener('click', async () => {
    try { await navigator.clipboard.writeText(b.dataset.copy); b.textContent = 'Copied'; } catch { b.textContent = 'Select it'; }
    setTimeout(() => { b.textContent = 'Copy'; }, 1800);
  }));

  // ---- The waitlist ----
  const form = $('#waitlist');
  form.addEventListener('submit', async (e) => {
    e.preventDefault();
    const note = $('.wl-note', form), input = form.elements.email, button = $('button', form);
    const fail = (text) => { form.dataset.state = 'error'; note.textContent = text; input.setAttribute('aria-invalid', 'true'); input.focus(); };
    if (!input.value.trim() || !input.checkValidity()) return fail('That doesn’t look like an email address.');
    button.disabled = true;
    try {
      const r = await fetch(form.action, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ email: input.value.trim(), website: form.elements.website.value }) });
      if (r.ok) { form.dataset.state = 'done'; note.textContent = 'You’re on the list. We’ll write once, when it opens.'; } else fail(r.status === 422 ? 'That doesn’t look like an email address.' : r.status === 429 ? 'Too many tries. Wait a few minutes.' : 'Something went wrong here. Try again in a minute.');
    } catch { fail('You seem to be offline. Try again in a minute.'); }
    button.disabled = false;
  });
}
