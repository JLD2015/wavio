// Draws the app icons in deploy/pwa/icons/ from the mark (needs Playwright with Chromium):
//   node tools/pwa-icons.mjs deploy/pwa/icons/
import { createRequire } from 'node:module';
import { writeFileSync } from 'node:fs';
const { chromium } = createRequire(import.meta.url)('playwright');
const dir = process.argv[2];
// The mark: one wave, carrying you. Two half circles of radius 9 on a 48-unit square, and the
// dot (you) at the centre of the second, so the space around it is even.
const WAVE = 'M6 24A9 9 0 0 1 24 24A9 9 0 0 0 42 24';
const mark = (ink, dot) => `<path d="${WAVE}" fill="none" stroke="${ink}" stroke-width="6.4" stroke-linecap="round"/><circle cx="33" cy="24" r="3.6" fill="${dot}"/>`;
// scale = share of the canvas the mark's 48-unit square takes. iOS and Android cut the corners
// themselves, so the tiles that go to them are square; round only where nothing masks the icon.
const svg = (size, { round = 0, scale, badge }) => `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 100 100">
  <defs><linearGradient id="g" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#ffffff"/><stop offset="1" stop-color="#eef0f4"/></linearGradient></defs>
  ${badge ? '' : `<rect width="100" height="100" rx="${round}" fill="url(#g)"/>`}
  <g transform="translate(50 50) scale(${scale * 100 / 48}) translate(-24 -24)">${badge ? mark('#fff', '#fff') : mark('#111113', '#007aff')}</g></svg>`;
const jobs = [
  ['icon-192.png', 192, { round: 22.5, scale: .78 }],
  ['icon-512.png', 512, { round: 22.5, scale: .78 }],
  ['maskable-512.png', 512, { scale: .6 }],
  ['apple-touch-icon.png', 180, { scale: .78 }],
  ['apple-touch-icon-167.png', 167, { scale: .78 }],
  ['apple-touch-icon-152.png', 152, { scale: .78 }],
  ['favicon-32.png', 32, { round: 22.5, scale: .8 }],
  ['badge-96.png', 96, { badge: true, scale: .96 }],
];
writeFileSync(dir + 'icon.svg', svg(1024, { scale: .78 }).replace(' width="1024" height="1024"', '') + '\n');
const b = await chromium.launch();
for (const [name, size, o] of jobs) {
  const p = await b.newPage({ viewport: { width: size, height: size } });
  await p.setContent(`<body style="margin:0;background:transparent">${svg(size, o)}</body>`);
  await p.screenshot({ path: dir + name, omitBackground: true });
  await p.close();
}
await b.close();
