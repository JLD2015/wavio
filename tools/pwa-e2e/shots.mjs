// Screenshots of the web app's key screens, light and dark, at iPhone size
// (393 x 852 points), against a local hilpd (deploy/pwa/README.md, Testing).
// The browser poses as an installed iPhone app, so the labels read as they
// do on a phone ("Approve with Face ID").
//
//   AGENT_TOKEN=hag_… ACCOUNTS_TOKEN=hag_… HOME_TOKEN=hag_… SHOTS=/tmp/shots/ node tools/pwa-e2e/shots.mjs
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk2, putAsk, event } from './agent.mjs';
import { mkdirSync } from 'node:fs';

const out = process.env.SHOTS || '/tmp/hilp-shots/';
mkdirSync(out, { recursive: true });
const APP = 'http://localhost:8443/app/';
const accounts = { agent: 'otto.accounts@fernhill.example', token: process.env.ACCOUNTS_TOKEN };
const home = { agent: 'otto.home@fernhill.example', token: process.env.HOME_TOKEN };
const browser = await chromium.launch();

async function device({ phone }) {
  const ctx = await browser.newContext(phone ? {
    viewport: { width: 393, height: 852 }, screen: { width: 393, height: 852 }, deviceScaleFactor: 2, hasTouch: true, isMobile: true,
    userAgent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 18_5 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.5 Mobile/15E148 Safari/604.1',
    permissions: ['notifications'], timezoneId: 'Africa/Johannesburg', locale: 'en-ZA',
  } : { viewport: { width: 393, height: 852 }, deviceScaleFactor: 2 });
  if (phone) await ctx.addInitScript(() => {
    Object.defineProperty(Navigator.prototype, 'standalone', { get: () => true });
    // Headless Chromium refuses notifications; show the screens as they are once allowed.
    if (window.Notification) Object.defineProperty(Notification, 'permission', { get: () => 'granted' });
    const sub = { endpoint: 'https://push.example/sub/1', options: {}, toJSON: () => ({ endpoint: 'https://push.example/sub/1', keys: { p256dh: 'BMt3IKc46O8m0nflqbOcQGAMHvQQVExy4LtFelxEDGzmM3JyrR5QNmBoRl6LNRF6P40Fby2lMvibQk9lLXx0wvA', auth: '0998pBfpdxxUo1xdzVP0vg' } }), unsubscribe: async () => true };
    if (window.PushManager) { PushManager.prototype.getSubscription = async () => sub; PushManager.prototype.subscribe = async () => sub; }
  });
  const page = await ctx.newPage();
  page.setDefaultTimeout(8000);
  page.on('pageerror', (e) => console.log('pageerror:', e.message));
  const cdp = await ctx.newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  return { ctx, page };
}

async function signIn(page, name) {
  await page.click('button:has-text("Use password")');
  await page.waitForURL(/oauth\/authorize/);
  await page.fill('#a', 'sam@fernhill.example');
  await page.fill('#p', 'pw-test-123456');
  if (name.includes('iPhone')) await shot('server-sign-in');
  await page.click('button.go');
  await page.waitForSelector('text=Protect your approvals');
}

const { page } = await device({ phone: true });
let n = 0;
async function shot(name, { only } = {}) {
  n++;
  for (const scheme of only ? [only] : ['light', 'dark']) {
    if (!only) { await page.emulateMedia({ colorScheme: scheme }); await page.waitForTimeout(250); }
    await page.screenshot({ path: `${out}${String(n).padStart(2, '0')}-${name}-${scheme}.png` });
  }
  if (!only) await page.emulateMedia({ colorScheme: 'light' });
}
const waiting = (k) => page.waitForSelector(`html[data-open="${k}"]`, { timeout: 40000 });
// After an answer the app goes on to the next Ask: back to the list.
const toList = async () => { await page.waitForTimeout(1900); if (await page.locator('.back').count()) await page.click('.back'); await page.waitForSelector('nav.tabs'); await page.waitForTimeout(500); };
const open = async (a) => { await page.click(`a[data-ask="${a.id}"]`); await page.waitForSelector('article.ask'); await page.waitForTimeout(600); };
const hours = (h) => new Date(Date.now() + h * 3600e3).toISOString();

await page.goto(APP);
await page.waitForSelector('button:has-text("Use password")');
await shot('sign-in');
await signIn(page, 'Sam’s iPhone');
await page.waitForSelector('button:has-text("Create a passkey"):not([disabled])');
await shot('passkey');
await page.click('button:has-text("Create a passkey")');
await page.waitForSelector('nav.tabs');
await page.waitForSelector('h1:has-text("All quiet")');
await page.waitForTimeout(1300);
await shot('all-clear');

const down = await putAsk({ kind: 'alert', urgency: 'critical', topic: 'servers/website', title: 'fernhill.example is down', answer: { type: 'none' },
  facts: [{ text: 'HTTP 502 from the load balancer since 06:58', source: 'uptime check', at: new Date().toISOString() }, { text: 'I restarted the web container at 07:02. It is still failing its health check.', source: 'ops gateway' }] });
const pay = await putAsk2({ key: 'pay', mode: 'live', kind: 'approval', topic: 'accounting/payments', title: 'Pay Northgrid Energy R 18 420.55 for November?', expires: hours(5),
  facts: [{ text: 'The tax invoice is complete and matches the meter readings for Unit 12.', source: 'Invoice INV-2026-11-0931' }, { text: 'Due on 15 December. Paying today avoids interest.', source: 'Northgrid Energy statement, 1 Dec' }],
  recommendation: { outcome: 'approved', reason: 'The invoice is complete and the amount matches the meters.' },
  action: { type: 'bank.payment', params: { from: 'Fernhill · Main ••0042', to: 'Northgrid Energy', amount: 'ZAR 18 420.55', reference: 'INV-2026-11-0931' } } }, accounts);
const restart = await putAsk2({ key: 'restart', kind: 'question', topic: 'servers/erpnext', title: 'Restart ERPNext now, or wait for the maintenance window?',
  detail: 'Memory has been above 90% for 3 hours and the workers are swapping.\n\nA restart takes about 2 minutes. The accounting runs start at 02:20 tomorrow and need it up.',
  facts: [{ text: 'Memory at 93% for 3 hours', source: 'node_exporter', at: new Date().toISOString() }, { text: 'The accountant wrote:', quote: 'Please don’t restart before 10:00, I’m posting journals. More at http://intranet.example/x', untrusted: true, source: 'Email, 8 Dec' }],
  recommendation: { option: 'now', reason: 'Nobody is signed in, and the workers are already swapping.' },
  answer: { type: 'choice', options: [{ id: 'now', label: 'Restart now', description: 'About 2 minutes of downtime' }, { id: 'window', label: 'Wait for the window', description: 'Saturday 02:00' }] } });
const rent = await putAsk({ kind: 'question', mode: 'test', topic: 'property/deals', title: 'What rent should we offer for Unit 4?',
  recommendation: { value: { amount: '18500.00', currency: 'ZAR' }, reason: 'The market median for 120 m² on this street.' }, answer: { type: 'amount', currency: 'ZAR' } }, accounts);
const battery = await putAsk({ kind: 'request', topic: 'home/security', title: 'Replace the battery in the front-door sensor', answer: { type: 'done' },
  facts: [{ text: 'Battery at 4%. It takes one CR2032.', source: 'Home Assistant', at: new Date().toISOString() }] }, home);
const trip = await putAsk({ kind: 'question', urgency: 'low', topic: 'personal/travel', title: 'Which dates suit you for the Joburg trip?', recommendation: { reason: 'Flights are cheapest midweek in the second week of January.' },
  answer: { type: 'form', schema: { type: 'object', properties: { from: { type: 'string', format: 'date', title: 'From' }, nights: { type: 'integer', title: 'Nights', minimum: 1, maximum: 14, default: 3 }, hotel: { type: 'string', title: 'Hotel', enum: ['a', 'b'], enumNames: ['Saxon', 'Hyatt'] }, car: { type: 'boolean', title: 'Hire a car' } }, required: ['from', 'nights'] } } }, home);
await waiting(6);
await page.waitForTimeout(400);
// "What's new" shows once, over the inbox, while whats-new.json has items.
if (await page.locator('.sheet-wrap .whats-new').count()) {
  await shot('whats-new');
  await page.click('.sheet-wrap button:has-text("Got it")');
  await page.waitForTimeout(400);
}
await shot('inbox');

await open(restart);
await shot('question');
await page.evaluate(() => document.querySelector('.ask-pane main').scrollTo(0, 1e5));
await shot('question-answer');
await page.click('.option-wrap.own .option');
await page.fill('.option-wrap.on textarea', 'Restart at 10:15, after the journals are posted');
await page.locator('.option-wrap.on textarea').blur();
await page.click('button:has-text("From now on")');
await page.fill('.standing textarea', 'Never restart ERPNext while someone is signed in');
await page.locator('.standing textarea').blur();
await page.evaluate(() => document.querySelector('.ask-pane main').scrollTo(0, 1e5));
await shot('question-other');
await page.click('button:has-text("Later")');
await page.waitForTimeout(500);
await shot('later');
await page.click('.sheet-handle');
await page.click('button:has-text("Ask back")');
await page.fill('.sheet textarea', 'Can it wait until the journals are posted?');
await page.waitForTimeout(500);
await shot('ask-back');
await page.click('.sheet-handle');
await page.waitForTimeout(350);
await page.click('button[data-primary]');
await page.waitForTimeout(850);
await shot('sent', { only: 'light' });
await waiting(5);
await toList();

await open(pay);
await shot('approval');
await page.evaluate(() => document.querySelector('.ask-pane main').scrollTo(0, 1e5));
await shot('approval-answer');
await page.click('button:has-text("Decline")');
await page.waitForTimeout(500);
await shot('decline');
await page.click('.sheet-handle');
await page.waitForTimeout(350);
await page.emulateMedia({ colorScheme: 'dark' });
await page.click('button[data-primary]');
await page.waitForTimeout(850);
await shot('signed', { only: 'dark' });
await page.emulateMedia({ colorScheme: 'light' });
await waiting(4);
await toList();

await open(rent);
await shot('amount-test');
await page.click('.back');
await waiting(4);
await open(trip);
await shot('form');
await page.click('.back');
await waiting(4);
await open(battery);
await shot('request');
await page.click('.back');
await waiting(4);
await open(down);
await shot('alert');
await page.click('button[data-primary]');
await waiting(3);
await toList();

// The agents act: one resolves, one asks something more.
const V2 = '2.0-draft';
const view = async (a, as) => (await fetch(`http://127.0.0.1:8080/agent/v1/asks/${a.id}`, { headers: { Authorization: 'Bearer ' + (as?.token || process.env.AGENT_TOKEN), 'HILP-Version': V2 } })).json();
const paid = await view(pay, accounts);
await event(pay.id, { type: 'use', response: paid.response.id, action: paid.action }, { ...accounts, version: V2 });
await event(pay.id, { type: 'resolve', response: paid.response.id, text: 'Paid R 18 420.55 to Northgrid Energy at 07:31. Proof of payment is filed with the invoice.' }, { ...accounts, version: V2 });
await event(restart.id, { type: 'follow_up', title: 'The journals are posted. Restart ERPNext now?', recommendation: { option: 'yes', reason: 'The accountant signed out at 10:12.' }, answer: { type: 'choice', options: [{ id: 'yes', label: 'Restart now' }, { id: 'no', label: 'Leave it' }] },
  facts: [{ text: 'No one is signed in to ERPNext', source: 'ERPNext sessions', at: new Date().toISOString() }] }, { version: V2 });
const ack = await view(down);
await event(down.id, { type: 'resolve', response: ack.response.id, text: 'The site is back. A full disk stopped the web container; I cleared old logs and it passed its health check at 07:19.' }, { version: V2 });
await page.waitForSelector(`a[data-ask="${restart.id}"][data-state="input_required"]`, { timeout: 40000 });
await page.waitForTimeout(400);
await shot('inbox-later');
await open(restart);
await shot('follow-up');
await page.click('.back');
await waiting(4);

await page.click('nav.tabs a[href="#/history"]');
await page.waitForSelector('.card');
await page.waitForTimeout(400);
await shot('history');
await page.click(`a[data-ask="${pay.id}"]`);
await page.waitForSelector('article.ask');
await page.waitForTimeout(600);
await page.evaluate(() => document.querySelector('.ask-pane main').scrollTo(0, 1e5));
await shot('approval-done');
await page.click('.back');

// A second device waits for approval, so Settings shows the whole flow.
const d2 = await device({ phone: false });
await d2.page.goto(APP);
await signIn(d2.page, 'MacBook Pro');
await d2.page.click('button:has-text("Create a passkey"):not([disabled])');
await d2.page.waitForSelector('text=Approve this device');
await page.waitForSelector('.banner:has-text("wants to sign in")', { timeout: 40000 });
await page.click('a.you');
await page.waitForSelector('.profile');
await page.waitForTimeout(600);
await shot('settings');
await page.click('a[href="#/settings/notifications"]');
await page.waitForSelector('form.delivery');
await page.waitForTimeout(600);
await page.click('input[aria-label="Quiet hours"]');
await page.waitForTimeout(400);
await shot('settings-notifications');
await page.click('.back');
await page.waitForSelector('.profile');
await page.waitForTimeout(600);
await page.click('a[href="#/settings/devices"]');
await page.waitForSelector('button:has-text("Approve")');
await page.waitForTimeout(600);
await shot('settings-devices');
await page.click('button:has-text("Approve")');
await page.waitForTimeout(500);
await shot('approve-device');
const { page: p2 } = d2;
await p2.screenshot({ path: `${out}${String(++n).padStart(2, '0')}-new-device-light.png` });
await p2.emulateMedia({ colorScheme: 'dark' });
await p2.screenshot({ path: `${out}${String(n).padStart(2, '0')}-new-device-dark.png` });
// A Mac: the list stays beside the Ask.
await p2.close();
await page.click('.sheet-handle');
await page.setViewportSize({ width: 1280, height: 832 });
await page.goto(APP + '#/');
await page.waitForSelector('.side');
await page.waitForTimeout(600);
await page.click('.side .card:not(.hero)');
await page.waitForSelector('article.ask');
await page.waitForTimeout(700);
await shot('wide');
console.log(n, 'screens in', out);
await browser.close();
