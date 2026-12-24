// Typing your own answer with the on-screen keyboard up. The keyboard is
// simulated as Safari on iPhone reports it: the visual viewport gets shorter
// and slides over a page that keeps its size. The box being typed in and the
// send button stay in view, and scrolling moves the text and nothing else.
// Run on a fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const KEYBOARD = 336;
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2, isMobile: true, hasTouch: true });
await ctx.addInitScript(() => {
  const vv = new EventTarget();
  Object.assign(vv, { height: innerHeight, width: innerWidth, offsetTop: 0, offsetLeft: 0, pageTop: 0, pageLeft: 0, scale: 1 });
  Object.defineProperty(window, 'visualViewport', { get: () => vv });
  window.keyboard = (height, offsetTop = 0) => {
    const resized = vv.height !== innerHeight - height;
    vv.height = innerHeight - height; vv.offsetTop = offsetTop;
    vv.dispatchEvent(new Event(resized ? 'resize' : 'scroll'));
  };
});
const page = await ctx.newPage();
page.setDefaultTimeout(10000);
let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= !!v; };
page.on('pageerror', (e) => check('no page error: ' + e.message, false));
const cdp = await ctx.newCDPSession(page);
await cdp.send('WebAuthn.enable');
await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
await page.goto(APP);
await page.click('button:has-text("Use password")');
await page.waitForURL(/oauth\/authorize/);
await page.fill('#a', 'sam@fernhill.example');
await page.fill('#p', 'pw-test-123456');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});

const facts = Array.from({ length: 5 }, (_, i) => ({ text: `Fact ${i + 1}: the workers have been swapping for some time now, and it is getting slower`, source: 'node_exporter' }));
const q = await putAsk({ kind: 'question', topic: 'servers/erpnext', title: 'Restart ERPNext now, or wait for the window?', facts,
  recommendation: { option: 'now', reason: 'Nobody is signed in' }, answer: { type: 'choice', options: [{ id: 'now', label: 'Restart now' }, { id: 'window', label: 'Wait for the window' }] } });
const c = await putAsk({ kind: 'question', topic: 'servers/erpnext', title: 'Keep the logs for 90 days?', facts, recommendation: { value: true, reason: 'Matches the policy' }, answer: { type: 'confirm' } });

// Where things are, as the eye sees them: against the part above the keyboard.
const look = (box) => page.evaluate((box) => {
  const vv = window.visualViewport;
  const seen = (e) => { const r = e.getBoundingClientRect(); return { top: r.top - vv.offsetTop, bottom: r.bottom - vv.offsetTop }; };
  const send = [...document.querySelectorAll('button[data-primary]')].find((b) => b.offsetParent);
  return { box: seen(document.querySelector(box)), send: seen(send), dock: document.querySelector('.dock').offsetHeight,
    long: Math.max(document.documentElement.scrollHeight, document.querySelector('main').scrollHeight), room: vv.height, focused: document.activeElement === document.querySelector(box) };
}, box);
const inView = (l) => l.box.top >= 0 && l.box.bottom <= l.send.top && l.send.bottom <= l.room;

for (const [ask, start, box] of [[q, '.option-wrap.own .option', '.own-text'], [c, 'button.own-switch', '.own-text']]) {
  await page.goto(APP + '#/');
  await page.waitForSelector(`a[data-ask="${ask.id}"]`, { timeout: 40000 });
  await page.click(`a[data-ask="${ask.id}"]`);
  await page.waitForSelector('article.ask');
  await page.locator(start).scrollIntoViewIfNeeded();
  await page.click(start);
  await page.evaluate((k) => window.keyboard(k), KEYBOARD);
  await page.waitForTimeout(600);
  const name = ask === q ? 'something else' : 'my own words';
  let l = await look(box);
  check(`${name}: the box and the send button are in view above the keyboard`, l.focused && inView(l));
  // Safari slides the visible part down over the page as the person scrolls.
  const before = l;
  let steady = true;
  for (const y of [60, 180, 280, 336, 200, 0]) {
    await page.evaluate(([k, y]) => window.keyboard(k, y), [KEYBOARD, y]);
    await page.waitForTimeout(60);
    l = await look(box);
    steady &&= l.dock === before.dock && l.long === before.long && Math.abs(l.send.bottom - before.send.bottom) <= 1;
  }
  check(`${name}: scrolling changes no heights, and the send button stays put`, steady);
  await page.fill(box, 'Restart it at 10:15.\nThe journals are posted by then.\nTell me when it is back.\nIf it takes more than five minutes,\nask me again before you\ntry anything else.');
  await page.waitForTimeout(400);
  l = await look(box);
  check(`${name}: the box grows and stays in view`, l.send.bottom <= l.room && l.box.bottom <= l.send.top);
  // The server records that it was seen, and the app hears of it: nothing is redrawn.
  await page.waitForTimeout(2500);
  check(`${name}: what was typed is still there`, (await page.inputValue(box)).startsWith('Restart it at 10:15.') && (await look(box)).focused);
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}typing-${ask === q ? 'choice' : 'own'}.png` });
  await page.evaluate(() => { document.activeElement.blur(); window.keyboard(0); });
  await page.waitForTimeout(400);
  check(`${name}: with the keyboard gone, Ask back, Later and Decline return`, await page.isVisible('.dock-secondary'));
}
await browser.close();
process.exit(ok ? 0 : 1);
