// DOM helpers. Everything from the server or an agent goes in as text
// (textContent), never as HTML: an Ask can quote a third party's words.

export function h(tag, attrs, ...children) {
  const el = document.createElement(tag);
  if (attrs) {
    for (const [k, v] of Object.entries(attrs)) {
      if (v === undefined || v === null || v === false) continue;
      if (k === 'class') el.className = v;
      else if (k.startsWith('on') && typeof v === 'function') el.addEventListener(k.slice(2), v);
      else if (k === 'dataset') Object.assign(el.dataset, v);
      else if (k in el && typeof v !== 'string') el[k] = v;
      else el.setAttribute(k, v === true ? '' : v);
    }
  }
  append(el, children);
  return el;
}

function append(el, children) {
  for (const c of children) {
    if (c === null || c === undefined || c === false) continue;
    if (Array.isArray(c)) append(el, c);
    else el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

export function mount(root, ...children) {
  root.replaceChildren();
  append(root, children);
}

export function toast(text, kind = '') {
  document.querySelectorAll('.toast').forEach((t) => t.remove());
  const t = h('div', { class: 'toast ' + kind, role: 'status' }, text);
  document.body.append(t);
  setTimeout(() => t.classList.add('out'), 3200);
  setTimeout(() => t.remove(), 3700);
}

// A bottom sheet: the app's one kind of dialog. `build(close)` returns its
// content. Closes on the backdrop, the handle, a swipe down and Escape.
export function sheet(title, build, { label } = {}) {
  const prev = document.activeElement;
  const panel = h('div', { class: 'sheet', role: 'dialog', 'aria-modal': 'true', 'aria-label': label || title || 'Dialog' });
  const wrap = h('div', { class: 'sheet-wrap' }, h('div', { class: 'sheet-back' }), panel);
  let closed = false;
  const close = () => {
    if (closed) return;
    closed = true;
    wrap.classList.add('out');
    document.removeEventListener('keydown', onKey);
    window.visualViewport?.removeEventListener('resize', lift);
    setTimeout(() => wrap.remove(), 260);
    if (prev && prev.isConnected) prev.focus({ preventScroll: true });
  };
  const onKey = (e) => { if (e.key === 'Escape') close(); };
  // Keep the sheet above the on-screen keyboard.
  const lift = () => {
    const vv = window.visualViewport;
    wrap.style.setProperty('--kb', Math.max(0, window.innerHeight - vv.height - vv.offsetTop) + 'px');
  };
  wrap.firstChild.addEventListener('click', close);
  // Swipe down to close, as iOS sheets do, once the content is scrolled to its top.
  let y0 = null, t0 = 0, dy = 0;
  panel.addEventListener('touchstart', (e) => {
    y0 = panel.scrollTop <= 0 && e.touches.length === 1 ? e.touches[0].clientY : null;
    t0 = e.timeStamp; dy = 0;
  }, { passive: true });
  panel.addEventListener('touchmove', (e) => {
    if (y0 === null) return;
    dy = Math.max(0, e.touches[0].clientY - y0);
    if (dy) e.preventDefault();
    panel.style.transition = 'none';
    panel.style.transform = dy ? `translateY(${dy}px)` : '';
  }, { passive: false });
  panel.addEventListener('touchend', (e) => {
    if (y0 === null) return;
    y0 = null;
    if (dy > panel.offsetHeight / 3 || (dy > 30 && dy / (e.timeStamp - t0) > 0.6)) return close();
    panel.style.transition = '';
    panel.style.transform = '';
  });
  append(panel, [h('button', { class: 'sheet-handle', type: 'button', 'aria-label': 'Close', onclick: close }), title ? h('h2', { class: 'sheet-title' }, title) : null, build(close)]);
  document.addEventListener('keydown', onKey);
  window.visualViewport?.addEventListener('resize', lift);
  document.body.append(wrap);
  // Only a field the sheet can't do without brings up the keyboard; an optional
  // note would cover the choices under it.
  const first = panel.querySelector('[autofocus]');
  if (first) first.focus({ preventScroll: true });
  return { close, el: wrap };
}

// An iOS-style switch around a real checkbox.
export function toggle(attrs) {
  // The `switch` attribute makes Safari on iOS tick the Taptic Engine.
  return h('input', { type: 'checkbox', class: 'switch', role: 'switch', switch: '', ...attrs });
}

// A light tap you can feel, where the platform offers one: vibration on
// Android; on iOS, toggling a hidden switch (Safari 17.4 and later).
let hapticLabel = null;
export function haptic() {
  try {
    if (navigator.vibrate) { navigator.vibrate(8); return; }
    if (!hapticLabel) {
      const input = h('input', { type: 'checkbox', switch: '', id: 'haptic', hidden: true, tabindex: '-1', 'aria-hidden': 'true' });
      hapticLabel = h('label', { for: 'haptic', hidden: true });
      document.body.append(input, hapticLabel);
    }
    hapticLabel.click();
  } catch { /* no haptics here */ }
}

// Keep an amount on one line: "R 18 420.55" or "FY 2026" never breaks at the
// spaces between a currency or digits and the digits after it.
export function unbroken(text) {
  return String(text).replace(/(?<=\d|\b[A-Z]{1,3}) (?=\d)/g, '\u00a0');
}

export function plural(n, one, many) {
  return n === 1 ? one : (many || one + 's');
}

// "2m", "3h", "5d": the age of something, as short as a glance.
export function ago(iso) {
  if (!iso) return '';
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return 'now';
  if (s < 3600) return Math.floor(s / 60) + 'm';
  if (s < 86400) return Math.floor(s / 3600) + 'h';
  if (s < 7 * 86400) return Math.floor(s / 86400) + 'd';
  return new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short' });
}

// "Today", "Yesterday", or the date: the heading for a day in a list.
export function dayLabel(iso) {
  const d = new Date(iso);
  const start = (x) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
  const days = Math.round((start(new Date()) - start(d)) / 86400e3);
  if (days === 0) return 'Today';
  if (days === 1) return 'Yesterday';
  return d.toLocaleDateString(undefined, days < 7 ? { weekday: 'long' } : { weekday: 'short', day: 'numeric', month: 'long' });
}

const rtf = new Intl.RelativeTimeFormat(undefined, { numeric: 'auto' });

export function relative(iso) {
  if (!iso) return '';
  const diff = (new Date(iso).getTime() - Date.now()) / 1000;
  const abs = Math.abs(diff);
  if (abs < 60) return rtf.format(Math.round(diff), 'second');
  if (abs < 3600) return rtf.format(Math.round(diff / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), 'hour');
  return rtf.format(Math.round(diff / 86400), 'day');
}

export function when(iso, tz) {
  if (!iso) return '';
  const d = new Date(iso);
  const opts = { dateStyle: 'medium', timeStyle: 'short' };
  try { return d.toLocaleString(undefined, tz ? { ...opts, timeZone: tz } : opts); } catch { return d.toLocaleString(undefined, opts); }
}

export function busy(button, promise) {
  button.disabled = true;
  button.classList.add('busy');
  return Promise.resolve(promise).finally(() => { button.disabled = false; button.classList.remove('busy'); });
}

export function shortKey(k) {
  return k ? k.slice(0, 8) : '';
}
