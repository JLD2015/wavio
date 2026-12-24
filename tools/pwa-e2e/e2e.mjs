// End-to-end test of the web app against a local hilpd (deploy/pwa/README.md,
// Testing): two browsers with virtual passkeys, an agent asking six kinds of
// Ask, an A2 approval, the offline outbox, and approving a second device.
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
import { mkdirSync } from 'node:fs';
const shots = process.env.SHOTS || '/tmp/hilp-shots/';
mkdirSync(shots, { recursive: true });
const APP = 'http://localhost:8443/app/';
const log = (...a) => console.log('•', ...a);
const browser = await chromium.launch();

async function device(name) {
  const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
  const page = await ctx.newPage();
  page.on('pageerror', (e) => log(name, 'pageerror:', e.message));
  page.on('console', (m) => { if (m.type() === 'error') log(name, 'console:', m.text()); });
  const cdp = await ctx.newCDPSession(page);
  await cdp.send('WebAuthn.enable');
  await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
  return { ctx, page, cdp };
}

async function signIn(page) {
  await page.goto(APP);
  await page.click('button:has-text("Use password")');
  await page.waitForURL(/oauth\/authorize/);
  await page.fill('#a', 'sam@fernhill.example');
  await page.fill('#p', 'pw-test-123456');
  await page.click('button.go');
  await page.waitForSelector('text=Protect your approvals');
}

// Device 1: first device, passkey → verified.
const d1 = await device('phone');
await signIn(d1.page);
await d1.page.screenshot({ path: shots + '02-setup.png' });
await d1.page.click('button:has-text("Create a passkey"):not([disabled])');
await d1.page.waitForSelector('nav.tabs');
log('device 1 verified, inbox shown:', await d1.page.textContent('main'));
// "What's new" opens once, shortly after the app starts, while whats-new.json has items: dismiss it
// before the test taps anything, or it covers the tap.
await d1.page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => d1.page.click('.sheet-wrap button:has-text("Got it")'), () => {});

const waiting = (n, timeout = 15000) => d1.page.waitForSelector(`html[data-open="${n}"]`, { timeout });

// Agent asks; the open app gets them by long-poll.
const q = await putAsk({ topic: 'servers/erpnext', kind: 'question', title: 'Restart ERPNext now, or wait for the maintenance window?', detail: 'Memory has been above 90% for 3 hours.\nThe workers are swapping.',
  facts: [{ text: 'Memory 93% for 3 h', source: 'node_exporter', at: new Date().toISOString() }, { text: 'The accountant wrote:', quote: 'Please don’t restart before 10:00. http://evil.example/x', untrusted: true, source: 'email, 8 Dec' }],
  recommendation: { option: 'now', reason: 'Nobody is using it before 07:00' },
  answer: { type: 'choice', options: [{ id: 'now', label: 'Restart now' }, { id: 'window', label: 'Wait for the window', description: 'Saturday 02:00' }, { id: 'other', label: 'Something else', text: 'required' }] } });
const ap = await putAsk({ topic: 'accounting/audit', kind: 'approval', title: 'Book the Fernhill year-end close for FY2026? Profit falls by R 16 350.',
  facts: [{ text: '14 closing entries; profit before tax R 1 204 300 to R 1 187 950', source: 'ERPNext PCV draft' }],
  recommendation: { option: 'approve', reason: 'Matches the audit report; no VAT effect' },
  answer: { type: 'choice', options: [{ id: 'approve', label: 'Approve' }, { id: 'change', label: 'Change', text: 'required' }] },
  action: { type: 'erpnext.period-close', params: { company: 'Fernhill', year: 'FY2026', net: '-16350.00 ZAR' } } });
const al = await putAsk({ kind: 'alert', urgency: 'critical', topic: 'servers/website', title: 'The website is down', answer: { type: 'none' }, facts: [{ text: 'HTTP 502 since 06:58', source: 'uptime check' }] });
const am = await putAsk({ kind: 'question', mode: 'test', topic: 'property/deals', title: 'What rent should we offer for Unit 4?', recommendation: { value: { amount: '18500.00', currency: 'ZAR' }, reason: 'Market median for 120 m²' }, answer: { type: 'amount', currency: 'ZAR' } });
const fm = await putAsk({ kind: 'question', topic: 'personal/travel', title: 'Which dates suit you for the Joburg trip?', urgency: 'low', recommendation: { reason: 'Fill in what suits you' },
  answer: { type: 'form', schema: { type: 'object', properties: { from: { type: 'string', format: 'date', title: 'From' }, nights: { type: 'integer', title: 'Nights', minimum: 1, maximum: 14 }, hotel: { type: 'string', title: 'Hotel', enum: ['a', 'b'], enumNames: ['Saxon', 'Hyatt'] }, car: { type: 'boolean', title: 'Hire a car' } }, required: ['from', 'nights'] } } });
const rq = await putAsk({ kind: 'request', topic: 'home', title: 'Replace the battery in the front-door sensor', answer: { type: 'done' } });
await waiting(6, 40000);
log('long-poll delivered 6 asks');
await d1.page.screenshot({ path: shots + '03-inbox.png', fullPage: true });

// After an answer the app may be on the next Ask: watch for a new one from the list.
const arrives = async (a) => { await d1.page.goto(APP + '#/'); await d1.page.waitForSelector(`a[href="#/ask/${a.id}"]`, { timeout: 40000 }); };
const primary = 'button[data-primary]';
const open = async (a) => { await d1.page.goto(APP + '#/ask/' + a.id); await d1.page.waitForSelector('article.ask'); await d1.page.waitForTimeout(200); };
const state = async (a) => (await (await fetch(`http://127.0.0.1:8080/agent/v1/asks/${a.id}`, { headers: { Authorization: 'Bearer ' + process.env.AGENT_TOKEN, 'HILP-Version': '2027-01' } })).json());

// Every answer can carry a note (value.text), whatever its type.
const note = async (t) => { await d1.page.click('button:has-text("Add a note")'); await d1.page.fill('textarea.note:visible', t); };
const hasNote = (s, t) => { if (s.responses?.[0]?.value?.text !== t) throw new Error('note missing: ' + JSON.stringify(s.responses?.[0]?.value)); };

await open(q); await d1.page.screenshot({ path: shots + '04-question.png', fullPage: true });
// The Ask offers its own "Something else": the app's own-answer row must not read the same.
if ((await d1.page.textContent('.option-wrap.own .option-label')).trim() !== 'Type your own answer') throw new Error('own row repeats the Ask\u2019s "Something else"');
await note('Only if nobody is posting');
await d1.page.click(primary);
await waiting(5);
let s = await state(q); log('question:', s.state, JSON.stringify(s.responses?.[0]?.value), s.responses?.[0]?.assurance);
hasNote(s, 'Only if nobody is posting');

await open(ap); await d1.page.screenshot({ path: shots + '05-approval.png', fullPage: true });
// An amount in a title never breaks across lines; the words around it still do.
if (!(await d1.page.textContent('article.ask h1')).includes('falls by R\u00a016\u00a0350.')) throw new Error('the amount in the title can break');
// A yes from before HILP 2.0 can't be withheld by a note, so none is offered.
if (await d1.page.isVisible('button:has-text("Add a note")')) throw new Error('a note is offered on an old approval');
await d1.page.click(primary);
await waiting(4);
s = await state(ap); log('approval:', s.state, JSON.stringify(s.responses?.[0]?.value), 'assurance', s.responses?.[0]?.assurance, 'proof', s.responses?.[0]?.proof?.type);

await open(am); await d1.page.screenshot({ path: shots + '06-amount-test.png', fullPage: true });
// Without set answers there is no "None of these": the link says what it does, and back.
{ const t = async () => (await d1.page.textContent('button.own-switch')).trim();
  if (await t() !== 'In my own words') throw new Error('amount own link: ' + await t());
  await d1.page.click('button.own-switch');
  if (await t() !== 'Enter an amount') throw new Error('amount own link, back: ' + await t());
  await d1.page.click('button.own-switch'); }
// Increase Contrast uses Apple's increased-contrast blue, in light and dark.
for (const [scheme, want] of [['light', '#1e6ef4'], ['dark', '#5cb8ff']]) {
  await d1.page.emulateMedia({ colorScheme: scheme, contrast: 'more' });
  const got = await d1.page.evaluate(() => getComputedStyle(document.documentElement).getPropertyValue('--accent').trim());
  if (got !== want) throw new Error(`Increase Contrast (${scheme}): --accent ${got}`);
}
await d1.page.emulateMedia({ colorScheme: 'light', contrast: 'no-preference' });
// A phone on its side: the answer bar is one row, and leaves the Ask most of the screen.
await d1.page.setViewportSize({ width: 844, height: 390 });
{ const h = (await d1.page.locator('.dock').boundingBox()).height;
  if (h > 90) throw new Error('landscape answer bar is ' + h + ' px tall'); }
await d1.page.setViewportSize({ width: 390, height: 844 });
// The recommended amount reads as the phone writes money; the field keeps the plain number.
{ const want = await d1.page.evaluate(() => new Intl.NumberFormat(undefined, { style: 'currency', currency: 'ZAR' }).format(18500));
  const got = await d1.page.textContent('.rec-value');
  if (got !== want) throw new Error(`recommended amount reads "${got}", not "${want}"`);
  if ((await d1.page.inputValue('input[inputmode=decimal]')) !== '18500.00') throw new Error('the amount field changed its number'); }
await d1.page.fill('input[inputmode=decimal]', '19000');
await note('Excluding VAT');
// The amount and the note are apart, spaced like every other answer.
{ const [a, b] = await Promise.all(['.amount', '.std-answer > textarea'].map((sel) => d1.page.locator(sel).first().boundingBox()));
  if (b.y - (a.y + a.height) < 8) throw new Error('amount and note touch: ' + (b.y - a.y - a.height)); }
await d1.page.click(primary);
await waiting(3);
s = await state(am); log('amount:', s.state, JSON.stringify(s.responses?.[0]?.value));
hasNote(s, 'Excluding VAT');

await open(fm); await d1.page.screenshot({ path: shots + '07-form.png', fullPage: true });
await d1.page.fill('input[type=date]', '2027-01-12');
await d1.page.fill('input[type=number]', '3');
await d1.page.selectOption('select', 'b');
await d1.page.check('.schema input[type=checkbox]');
await note('A room near the venue');
await d1.page.click(primary);
await waiting(2);
s = await state(fm); log('form:', s.state, JSON.stringify(s.responses?.[0]?.value));
hasNote(s, 'A room near the venue');

await open(al); await d1.page.screenshot({ path: shots + '08-alert.png', fullPage: true });
await note('I restarted Caddy');
await d1.page.click('button:has-text("Got it")');
await waiting(1);
s = await state(al); log('alert:', s.state, JSON.stringify(s.responses?.[0]?.value));
hasNote(s, 'I restarted Caddy');

// The person's own answer, {text} alone, when no offered answer fits.
const oc = await putAsk({ kind: 'question', topic: 'personal/inbox', title: 'Reply to Anna about Friday?', recommendation: { option: 'yes', reason: 'She asked twice' },
  answer: { type: 'choice', options: [{ id: 'yes', label: 'Send the draft' }, { id: 'no', label: 'Don’t reply' }] } });
const ob = await putAsk({ kind: 'question', topic: 'servers/erpnext', title: 'Keep the logs for 90 days?', recommendation: { value: true, reason: 'Matches the policy' }, answer: { type: 'confirm' } });
await arrives(ob);
await open(oc);
await d1.page.click('.option-wrap.own .option');
if ((await d1.page.textContent(primary)).trim() !== 'Send my answer') throw new Error('choice own: primary label ' + await d1.page.textContent(primary));
await d1.page.click(primary); // empty: refused, nothing sent
await d1.page.fill('textarea.own-text:visible', 'I already replied to her myself this morning');
await d1.page.screenshot({ path: shots + '08b-own-choice.png', fullPage: true });
await d1.page.click(primary);
await d1.page.waitForTimeout(1500);
s = await state(oc); log('own answer (choice):', s.state, JSON.stringify(s.responses?.[0]?.value));
if (JSON.stringify(s.responses?.[0]?.value) !== '{"text":"I already replied to her myself this morning"}') throw new Error('choice own answer wrong');
await open(ob);
if ((await d1.page.textContent('button.own-switch')).trim() !== 'In my own words') throw new Error('confirm own link text');
await d1.page.click('button.own-switch');
if (await d1.page.isVisible('button:has-text("Yes")')) throw new Error('confirm buttons still shown in own mode');
await d1.page.fill('textarea.own-text:visible', 'Keep 30 days, then archive to B2');
await d1.page.screenshot({ path: shots + '08c-own-confirm.png', fullPage: true });
await d1.page.click(primary + ':visible');
await d1.page.waitForTimeout(1500);
s = await state(ob); log('own answer (confirm):', s.state, JSON.stringify(s.responses?.[0]?.value));
if (JSON.stringify(s.responses?.[0]?.value) !== '{"text":"Keep 30 days, then archive to B2"}') throw new Error('confirm own answer wrong');

// A request ("I've done it"): typing turns the button into "Send my answer",
// which sends {text} alone, never done:true.
const od = await putAsk({ kind: 'request', topic: 'accounting/bank', title: 'Download the OVHcloud invoice into Invoice Filing', answer: { type: 'done' } });
await arrives(od);
await open(od);
if ((await d1.page.textContent(primary)).trim() !== 'I’ve done it') throw new Error('done: primary label ' + await d1.page.textContent(primary));
if (await d1.page.isVisible('button.own-switch')) throw new Error('done: own-answer switch shown');
await d1.page.fill('textarea.note:visible', 'Scan my emails to find this invoice');
if ((await d1.page.textContent(primary)).trim() !== 'Send my answer') throw new Error('done typed: primary label ' + await d1.page.textContent(primary));
await d1.page.screenshot({ path: shots + '08d-own-done.png', fullPage: true });
await d1.page.fill('textarea.note:visible', '');
if ((await d1.page.textContent(primary)).trim() !== 'I’ve done it') throw new Error('done cleared: primary label not restored');
await d1.page.fill('textarea.note:visible', 'Scan my emails to find this invoice');
await d1.page.click(primary);
await d1.page.waitForTimeout(1500);
s = await state(od); log('own answer (done):', s.state, JSON.stringify(s.responses?.[0]?.value));
if (JSON.stringify(s.responses?.[0]?.value) !== '{"text":"Scan my emails to find this invoice"}') throw new Error('done own answer wrong');

// Request: ask back.
await open(rq);
// Sheets follow a finger down: a short drag springs back, a long one closes.
await d1.cdp.send('Emulation.setTouchEmulationEnabled', { enabled: true });
const drag = async (dy) => {
  const b = await d1.page.locator('.sheet').boundingBox();
  const x = b.x + b.width / 2, y = b.y + 40;
  await d1.cdp.send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [{ x, y }] });
  for (let i = 1; i <= 10; i++) { await d1.cdp.send('Input.dispatchTouchEvent', { type: 'touchMove', touchPoints: [{ x, y: y + dy * i / 10 }] }); await d1.page.waitForTimeout(30); }
  const moved = (await d1.page.locator('.sheet').boundingBox()).y - b.y;
  if (Math.abs(moved - dy) > 2) throw new Error(`the sheet moved ${moved}, the finger ${dy}`);
  await d1.cdp.send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] });
  await d1.page.waitForTimeout(500);
};
await d1.page.click('button:has-text("Later")');
await d1.page.waitForSelector('.sheet');
await d1.page.waitForTimeout(500);
// Its note is optional: the keyboard stays down so it doesn't cover the choices.
if (await d1.page.evaluate(() => document.activeElement?.matches('textarea, input'))) throw new Error('Later focused its optional note');
await drag(40);
if (!(await d1.page.locator('.sheet-wrap').count())) throw new Error('a short drag closed the sheet');
if ((await d1.page.locator('.sheet').evaluate((e) => e.style.transform)) !== '') throw new Error('the sheet did not spring back');
await drag(500);
if (await d1.page.locator('.sheet-wrap').count()) throw new Error('swiping the sheet down did not close it');
log('sheet: springs back on a short drag, closes on a swipe down');
await d1.page.click('button:has-text("Ask back")');
await d1.page.waitForSelector('.sheet textarea');
if (!(await d1.page.evaluate(() => document.activeElement?.matches('.sheet textarea')))) throw new Error('Ask back did not focus its question');
await d1.page.fill('.sheet textarea', 'Which battery type?');
await d1.page.click('.sheet [data-sheet-primary]');
await waiting(0);
s = await state(rq); log('request ask-back:', s.state, s.responses?.[0]?.outcome, JSON.stringify(s.responses?.[0]?.value));

// Offline outbox: answer while the network is down, then come back.
const q2 = await putAsk({ kind: 'question', topic: 'servers/erpnext', title: 'Offline test: keep the backups for 30 days?', recommendation: { value: true, reason: 'Matches the policy' }, answer: { type: 'confirm' } });
await arrives(q2);
await open(q2);
await d1.ctx.setOffline(true);
await d1.page.click(primary);
await d1.page.waitForTimeout(1500);
await d1.page.screenshot({ path: shots + '09-offline.png', fullPage: true });
log('offline banner:', await d1.page.textContent('#status'));
s = await state(q2); log('while offline, server state:', s.state);
await d1.ctx.setOffline(false);
await d1.page.waitForTimeout(4000);
s = await state(q2); log('back online:', s.state, JSON.stringify(s.responses?.[0]?.value), 'responses', s.responses.length);

// Device 2: a new passkey → pending → approved from device 1.
const d2 = await device('laptop');
await signIn(d2.page);
await d2.page.click('button:has-text("Create a passkey"):not([disabled])');
await d2.page.waitForSelector('text=Approve this device');
const code = await d2.page.textContent('.code');
await d2.page.screenshot({ path: shots + '10-pending.png', fullPage: true });
log('device 2 pending, code', code);
// The new device says so on every screen, one tap from its approval.
await d1.page.waitForSelector('.banner:has-text("wants to sign in")', { timeout: 40000 });
await d1.page.click('.banner a:has-text("Review")');
await d1.page.waitForSelector('button:has-text("Approve")', { timeout: 40000 });
await d1.page.screenshot({ path: shots + '11-settings.png', fullPage: true });
await d1.page.click('button:has-text("Approve")');
log('code on device 1:', await d1.page.textContent('.sheet .code'), 'matches:', (await d1.page.textContent('.sheet .code')) === code);
await d1.page.screenshot({ path: shots + '11b-approve-device.png' });
await d1.page.click('.sheet [data-sheet-primary]');
await d1.page.waitForTimeout(1500);
await d2.page.click('button:has-text("I’ve approved it")');
await d2.page.waitForSelector('nav.tabs');
log('device 2 verified:', await d2.page.textContent('main'));
await d2.page.goto(APP + '#/history');
await d2.page.waitForTimeout(800);
await d2.page.screenshot({ path: shots + '12-history.png', fullPage: true });

// Device 1: a setting saves itself, and is there after a reload.
await d1.page.goto(APP + '#/settings/notifications');
await d1.page.waitForSelector('form.delivery');
// The time zone shows in full, not cut off.
if (await d1.page.locator('select[aria-label="Time zone"]').evaluate((e) => e.scrollWidth > e.clientWidth)) throw new Error('the time zone is cut off');
// A choice in a row is an iOS pop-up button: no box around the value.
if ((await d1.page.locator('select[aria-label="Lock screen shows"]').evaluate((e) => getComputedStyle(e).backgroundColor)) !== 'rgba(0, 0, 0, 0)') throw new Error('the Lock screen choice has a box');
const saved = d1.page.waitForResponse((r) => r.url().endsWith('/settings') && r.request().method() === 'PUT' && r.ok());
await d1.page.selectOption('select[aria-label="Remind me"]', '12');
await saved;
await d1.page.reload();
await d1.page.waitForSelector('form.delivery');
if ((await d1.page.inputValue('select[aria-label="Remind me"]')) !== '12') throw new Error('the reminder setting did not stay');
log('settings: a change saves itself');

// Service worker push handler, through CDP.
const sw = await d1.ctx.serviceWorkers();
log('service workers:', sw.map((w) => w.url()));
await browser.close();
