// The app's icons and brand mark, drawn here as SVG so the app ships no
// third-party code or icon font. Every icon is a 24-unit square, stroked
// with the current text colour.
const NS = 'http://www.w3.org/2000/svg';

const PATHS = {
  inbox: ['M4 13.5 6.6 6.3A2 2 0 0 1 8.5 5h7a2 2 0 0 1 1.9 1.3L20 13.5V17a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2v-3.5Z', 'M4 13.5h4.2a1 1 0 0 1 .9.6 3.2 3.2 0 0 0 5.8 0 1 1 0 0 1 .9-.6H20'],
  clock: ['M12 3.5a8.5 8.5 0 1 0 0 17 8.5 8.5 0 0 0 0-17Z', 'M12 7.5V12l3 2'],
  sliders: ['M4.5 8h8.5M19 8h.5M4.5 16h.5M11 16h8.5', 'M16 5.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5Z', 'M8 13.5a2.5 2.5 0 1 0 0 5 2.5 2.5 0 0 0 0-5Z'],
  back: ['M14.5 5.5 8 12l6.5 6.5'],
  chevron: ['M9.5 5.5 16 12l-6.5 6.5'],
  down: ['M5.5 9.5 12 16l6.5-6.5'],
  check: ['M5.5 12.5 10 17l8.5-9.5'],
  question: ['M9 9.2a3.1 3.1 0 1 1 4.6 2.7c-.9.5-1.6 1.2-1.6 2.3v.3', 'M12 17.9v.1'],
  approval: ['M12 3.5 5.5 6v5.6c0 4 2.7 7.2 6.5 8.9 3.8-1.7 6.5-4.9 6.5-8.9V6L12 3.5Z', 'M9 12l2.2 2.2L15.2 10'],
  request: ['M12 4.8a3.2 3.2 0 1 0 0 6.4 3.2 3.2 0 0 0 0-6.4Z', 'M5.5 19.5c.8-3.3 3.4-5 6.5-5s5.7 1.7 6.5 5'],
  notice: ['M12 11v6', 'M12 7.4v.1'],
  alert: ['M12 6v7.5', 'M12 17.5v.1'],
  faceid: ['M4 8.5V7a3 3 0 0 1 3-3h1.5M15.5 4H17a3 3 0 0 1 3 3v1.5M20 15.5V17a3 3 0 0 1-3 3h-1.5M8.5 20H7a3 3 0 0 1-3-3v-1.5', 'M9 9.5V11M15 9.5V11M12 9.5v3.2h-.8', 'M9 15c.8.8 1.8 1.2 3 1.2s2.2-.4 3-1.2'],
  key: ['M8.5 8.5a3.5 3.5 0 1 0 0 7 3.5 3.5 0 0 0 0-7Z', 'M12 12h8M17 12v2.6M20 12v2'],
  bell: ['M6.5 16.5V11a5.5 5.5 0 0 1 11 0v5.5L19 18H5l1.5-1.5Z', 'M10 20.5a2.2 2.2 0 0 0 4 0'],
  lock: ['M7 11h10a1.5 1.5 0 0 1 1.5 1.5v5A1.5 1.5 0 0 1 17 19H7a1.5 1.5 0 0 1-1.5-1.5v-5A1.5 1.5 0 0 1 7 11Z', 'M8.5 11V8.5a3.5 3.5 0 0 1 7 0V11'],
  reply: ['M10 7 5 12l5 5', 'M5 12h9a5 5 0 0 1 5 5v1'],
  moon: ['M19.5 14.2A8 8 0 0 1 9.8 4.5a8 8 0 1 0 9.7 9.7Z'],
  x: ['M6.5 6.5l11 11M17.5 6.5l-11 11'],
  sparkle: ['M12 4c.6 4.2 3.8 7.4 8 8-4.2.6-7.4 3.8-8 8-.6-4.2-3.8-7.4-8-8 4.2-.6 7.4-3.8 8-8Z'],
  device: ['M8.5 3.5h7a2 2 0 0 1 2 2v13a2 2 0 0 1-2 2h-7a2 2 0 0 1-2-2v-13a2 2 0 0 1 2-2Z', 'M11 17.5h2'],
  share: ['M12 14.5V4M8.5 7.5 12 4l3.5 3.5', 'M7.5 10.5H7a2 2 0 0 0-2 2V18a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2v-5.5a2 2 0 0 0-2-2h-.5'],
  arrow: ['M5 12h14M13 6l6 6-6 6'],
  plus: ['M12 5.5v13M5.5 12h13'],
  send: ['M12 19V5.5M6 11.5l6-6 6 6'],
  agent: ['M7 8.5h10a2.5 2.5 0 0 1 2.5 2.5v5a2.5 2.5 0 0 1-2.5 2.5H7A2.5 2.5 0 0 1 4.5 16v-5A2.5 2.5 0 0 1 7 8.5Z', 'M12 8.5V5.2M9.5 13v1.2M14.5 13v1.2'],
  rule: ['M6 5.5h12M6 12h12M6 18.5h7'],
  offline: ['M4 4l16 16', 'M8.6 8.7A6 6 0 0 0 6.5 18H17M19.6 16.5A4.5 4.5 0 0 0 17 9.6a6 6 0 0 0-4.6-3.5'],
};

function svg(attrs, ...kids) {
  const el = document.createElementNS(NS, 'svg');
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  el.append(...kids);
  return el;
}

function node(tag, attrs) {
  const el = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  return el;
}

export function icon(name, cls = '') {
  const paths = PATHS[name] || PATHS.notice;
  return svg({ viewBox: '0 0 24 24', class: 'icon ' + cls, 'aria-hidden': 'true', fill: 'none', stroke: 'currentColor', 'stroke-width': '1.9', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' },
    ...paths.map((d) => node('path', { d })));
}

// The verified seal: a filled disc with a tick.
export function seal(cls = '') {
  return svg({ viewBox: '0 0 24 24', class: 'icon seal ' + cls, 'aria-hidden': 'true' },
    node('circle', { cx: 12, cy: 12, r: 9, fill: 'currentColor' }),
    node('path', { d: 'M8 12.4l2.7 2.7 5.3-6', fill: 'none', stroke: '#fff', 'stroke-width': '2.1', 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }));
}

// The mark: one wave, carrying you (the dot). It is the app icon's drawing
// (tools/pwa-icons.mjs).
export function mark() {
  return svg({ viewBox: '0 0 48 48', class: 'mark', 'aria-hidden': 'true' },
    node('path', { fill: 'none', stroke: 'currentColor', 'stroke-linecap': 'round', 'stroke-width': '6.4', d: 'M6 24A9 9 0 0 1 24 24A9 9 0 0 0 42 24' }),
    node('circle', { class: 'dot', cx: 33, cy: 24, r: 3.6 }));
}

// The wave as a line that runs: sine periods of 64 points, drawn from two
// curves each. The stylesheet moves it by one period, for ever, and flattens
// it when nothing is waiting.
export function wave(periods = 40, cls = '') {
  const half = (d) => `c11.65 ${-16 * d} 20.35 ${-16 * d} 32 0`;
  return svg({ viewBox: `0 0 ${periods * 64} 32`, width: periods * 64, height: 32, class: 'wave-line ' + cls, 'aria-hidden': 'true' },
    node('path', { d: 'M0 16' + (half(1) + half(-1)).repeat(periods), fill: 'none', stroke: 'currentColor', 'stroke-width': 3, 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke' }));
}

// An agent's voice: a wave of its own, always the same for the same address,
// so you know who is asking before you read the name.
const SHAPES = [() => 1, (t) => Math.sin(Math.PI * t), (t) => 1 - 0.8 * t, (t) => 0.2 + 0.8 * t, (t) => Math.abs(Math.cos(Math.PI * t)) * 0.85 + 0.15];
export function voice(id) {
  let n = 2166136261 ^ 19; // the start that keeps the most voices apart
  for (const c of String(id)) n = Math.imul(n ^ c.charCodeAt(0), 16777619) >>> 0;
  n = (n ^ (n >>> 15)) >>> 0;
  const shape = SHAPES[n % SHAPES.length];
  const turns = [1, 1.5, 2, 3][(n >>> 5) % 4];
  const up = (n >>> 9) & 1 ? 1 : -1;
  const pts = Array.from({ length: 49 }, (_, i) => {
    const t = i / 48;
    return (8 + 24 * t).toFixed(2) + ' ' + (20 - up * 9 * shape(t) * Math.sin(2 * Math.PI * turns * t)).toFixed(2);
  });
  return svg({ viewBox: '0 0 40 40', class: 'voice', 'aria-hidden': 'true' },
    node('path', { d: 'M' + pts.join('L'), fill: 'none', stroke: 'currentColor', 'stroke-width': 2.6, 'stroke-linecap': 'round', 'stroke-linejoin': 'round' }));
}
