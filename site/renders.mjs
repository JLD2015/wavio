// The website's pictures of the app, taken from the app itself: run it again
// whenever the app's look changes. It needs a local hilpd on a fresh database
// (deploy/pwa/README.md, Testing locally) with three made-up agents, and the
// tokens it printed for them:
//
//   hilpd agent add --may-interrupt=yes otto.finance@fernhill.example sam@fernhill.example Otto
//   hilpd agent add --may-interrupt=yes juno.servers@fernhill.example sam@fernhill.example Juno
//   hilpd agent add --may-interrupt=yes wren.home@fernhill.example sam@fernhill.example Wren
//   OTTO=hag_… JUNO=hag_… WREN=hag_… OUT=/tmp/renders/ node site/renders.mjs
//
// It writes PNGs to OUT; site/README.md says how they become src/app/*.webp.
import { createRequire } from 'node:module';
import { mkdirSync } from 'node:fs';
import { putAsk2, event } from '../tools/pwa-e2e/agent.mjs';
const { chromium } = createRequire(import.meta.url)('playwright');

const out = process.env.OUT || '/tmp/renders/';
mkdirSync(out, { recursive: true });
const V = '2.0-draft';
const as = (token) => ({ token, version: V });
const otto = as(process.env.OTTO), juno = as(process.env.JUNO), wren = as(process.env.WREN);
const hours = (h) => new Date(Date.now() + h * 3600e3).toISOString();
const PHONE = { width: 393, height: 852 };

const browser = await chromium.launch();
const ctx = await browser.newContext({
  viewport: PHONE, screen: PHONE, deviceScaleFactor: 3, hasTouch: true, isMobile: true, locale: 'en-US', timezoneId: 'Africa/Johannesburg', permissions: ['notifications'],
  userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1',
});
await ctx.addInitScript(() => {
  Object.defineProperty(Navigator.prototype, 'standalone', { get: () => true });
  if (window.Notification) Object.defineProperty(Notification, 'permission', { get: () => 'granted' });
  const sub = { endpoint: 'https://push.example/sub/1', options: {}, toJSON: () => ({ endpoint: 'https://push.example/sub/1', keys: { p256dh: 'BMt3IKc46O8m0nflqbOcQGAMHvQQVExy4LtFelxEDGzmM3JyrR5QNmBoRl6LNRF6P40Fby2lMvibQk9lLXx0wvA', auth: '0998pBfpdxxUo1xdzVP0vg' } }), unsubscribe: async () => true };
  if (window.PushManager) { PushManager.prototype.getSubscription = async () => sub; PushManager.prototype.subscribe = async () => sub; }
  // The room an iPhone keeps for its island and its home bar.
  const css = ':root{--safe-top:54px!important;--safe-bottom:30px!important} html.bare .dock, html.bare header.nav{visibility:hidden}';
  document.addEventListener('DOMContentLoaded', () => { const s = new CSSStyleSheet(); s.replaceSync(css); document.adoptedStyleSheets = [s]; });
});
const page = await ctx.newPage();
page.setDefaultTimeout(8000);
page.on('pageerror', (e) => console.log('pageerror:', e.message));
const cdp = await ctx.newCDPSession(page);
await cdp.send('WebAuthn.enable');
await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });

const shot = async (name, opt = {}) => { await page.screenshot({ path: `${out}${name}.png`, ...opt }); };
const both = async (name) => {
  await shot(name);
  await page.emulateMedia({ colorScheme: 'dark' }); await page.waitForTimeout(700);
  await shot(name + '-dark');
  await page.emulateMedia({ colorScheme: 'light' }); await page.waitForTimeout(700);
};
const waiting = (k) => page.waitForSelector(`html[data-open="${k}"]`, { timeout: 40000 });
const toList = async () => { await page.evaluate(() => { location.hash = '#/'; }); await page.waitForSelector('nav.tabs'); await page.waitForTimeout(700); };
const open = async (a) => { await page.evaluate((id) => { location.hash = '#/ask/' + id; }, a.id); await page.waitForSelector('article.ask'); await page.waitForTimeout(800); };
// An Ask at its full length without its bars, and the bars on their own: the
// website puts them back together and scrolls the one under the other.
async function layers(name) {
  await shot(name);
  await shot(name + '-nav', { clip: { x: 0, y: 0, width: 393, height: 116 } });
  const dock = await page.locator('.dock').boundingBox();
  await shot(name + '-dock', { clip: { x: 0, y: Math.floor(dock.y), width: 393, height: 852 - Math.floor(dock.y) } });
  await page.evaluate(() => document.documentElement.classList.add('bare'));
  const tall = await page.evaluate(() => document.querySelector('.ask-pane main').scrollHeight + document.querySelector('.dock').offsetHeight);
  await page.setViewportSize({ width: 393, height: tall });
  await page.waitForTimeout(500);
  const end = await page.evaluate(() => Math.ceil(document.querySelector('.ask-pane main').getBoundingClientRect().bottom));
  await shot(name + '-long', { clip: { x: 0, y: 0, width: 393, height: end } });
  console.log(name, 'long', end, 'dock', 852 - Math.floor(dock.y), 'sections', JSON.stringify(await page.evaluate(() => Object.fromEntries(['.ask-head', 'article h1, .ask h1', '.action', '.rec', '.facts', '.timeline'].map((s) => { const e = document.querySelector(s); const r = e && e.getBoundingClientRect(); return [s, r && [Math.round(r.top), Math.round(r.bottom)]]; })))));
  await page.evaluate(() => document.documentElement.classList.remove('bare'));
  await page.setViewportSize(PHONE);
  await page.waitForTimeout(400);
}

await page.goto('http://localhost:8443/app/');
await page.click('button:has-text("Use password")');
await page.waitForURL(/oauth\/authorize/);
await page.fill('#a', 'sam@fernhill.example');
await page.fill('#p', 'pw-test-123456');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 2500 }).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});
await page.waitForTimeout(1500);
await both('quiet');

const pay = await putAsk2({ key: 'payments/INV-2026-11-0931', mode: 'live', kind: 'approval', topic: 'finance/payments', title: 'Pay Northgrid Energy $18,420.55 for November?', expires: hours(5),
  recommendation: { outcome: 'approved', reason: 'The invoice is complete and the amount matches the meters.' },
  facts: [{ text: 'The invoice matches the meter readings for all four units.', source: 'Invoice INV-2026-11-0931' },
    { text: 'Northgrid wrote:', quote: 'Payment is due by 31 December. After that, 2% interest a month applies.', untrusted: true, source: 'Email, 21 Dec' }],
  action: { type: 'bank.payment', params: { from: 'Operating ••4471', to: 'Northgrid Energy', amount: 'USD 18,420.55', reference: 'INV-2026-11-0931' } } }, otto);
const restart = await putAsk2({ key: 'db/restart', kind: 'question', topic: 'servers/database', title: 'Restart the database now, or wait until Saturday?', expires: hours(20),
  facts: [{ text: 'Memory at 93% for 3 hours', source: 'Monitoring' }, { text: 'Nobody has been signed in since 18:40', source: 'Sessions' }],
  recommendation: { option: 'now', reason: 'Nobody is signed in, and it is already slowing down.' },
  answer: { type: 'choice', options: [{ id: 'now', label: 'Restart now', description: 'About 2 minutes of downtime' }, { id: 'window', label: 'Wait until Saturday', description: 'The usual window, 02:00' }] } }, juno);
const rent = await putAsk2({ key: 'unit4', kind: 'question', topic: 'property/leases', title: 'What rent should we offer for Unit 4?', recommendation: { value: { amount: '1850.00', currency: 'USD' }, reason: 'The median for two bedrooms on this street.' }, answer: { type: 'amount', currency: 'USD' } }, otto);
const battery = await putAsk2({ key: 'door', kind: 'request', topic: 'home/security', title: 'Replace the battery in the front-door sensor', answer: { type: 'done' }, facts: [{ text: 'It is at 4%, and takes one CR2032.', source: 'Door sensor' }] }, wren);
await waiting(4);
await page.waitForTimeout(700);
await both('list');
await open(pay);
await layers('pay');
await page.emulateMedia({ colorScheme: 'dark' }); await page.waitForTimeout(600); await shot('pay-dark'); await page.emulateMedia({ colorScheme: 'light' });
await open(restart);
await both('restart');
await layers('restart');

const down = await putAsk2({ key: 'down', kind: 'alert', urgency: 'critical', topic: 'servers/website', title: 'fernhill.example is down',
  facts: [{ text: 'No answer from the website since 03:09', source: 'Uptime check' }, { text: 'I restarted it at 03:11. It is still failing its health check.', source: 'Juno' }] }, juno);
await toList();
await waiting(5);
await page.waitForTimeout(700);
await both('urgent');
await open(down);
await both('down');

// A Mac: the list stays beside the Ask.
await toList();
await event(down.id, { type: 'withdraw', reason: 'It is back' }, juno);
await waiting(4);
await page.setViewportSize({ width: 1280, height: 800 });
await page.evaluate(() => document.adoptedStyleSheets[0].replaceSync(''));
await toList();
await open(pay);
await both('wide');
await page.evaluate(() => document.adoptedStyleSheets[0].replaceSync(':root{--safe-top:54px!important;--safe-bottom:30px!important}'));
await page.setViewportSize(PHONE);

await open(pay);
await page.waitForTimeout(400);
await page.click('button[data-primary]');
await page.waitForSelector('.celebrate');
await page.waitForTimeout(800);
await shot('signed');
await waiting(3);
await page.waitForTimeout(2200);
await shot('next');
const view = async (a, who) => (await fetch(`http://127.0.0.1:8080/agent/v1/asks/${a.id}`, { headers: { Authorization: 'Bearer ' + who.token, 'HILP-Version': V } })).json();
const paid = await view(pay, otto);
await event(pay.id, { type: 'use', response: paid.response.id, action: paid.action }, otto);
await event(pay.id, { type: 'resolve', response: paid.response.id, text: 'Paid $18,420.55 to Northgrid Energy at 07:31.' }, otto);
await page.waitForTimeout(1500);
await open(pay);
await layers('paid').catch((e) => console.log('paid layers:', e.message.split('\n')[0]));
await shot('paid');
await browser.close();
