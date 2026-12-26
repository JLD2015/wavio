// The flow from one Ask to the next: an answer brings up the next in line,
// "more" passes one over, what can wait is never pushed on someone, and back
// always leads to the list. Then the layouts nobody has at hand: the smallest
// iPhone at a very large text size (nothing may be cut off sideways), and a
// wide screen. Run on a fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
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
check('nothing waiting: the wave lies flat', (await page.getAttribute('html', 'data-wave')) === 'flat' && (await page.textContent('#title')) === 'All quiet.');

const yes = { recommendation: { value: true, reason: 'It fits' }, answer: { type: 'confirm' } };
const at = (h) => new Date(Date.now() + h * 3600e3).toISOString();
const urgent = await putAsk({ kind: 'question', urgency: 'critical', title: 'Fail over the database?', ...yes });
const a = await putAsk({ kind: 'question', title: 'First in line?', expires: at(10), ...yes });
const b = await putAsk({ kind: 'question', title: 'Second in line?', expires: at(11), ...yes });
const c = await putAsk({ kind: 'question', title: 'Third in line?', expires: at(12), ...yes });
const low = await putAsk({ kind: 'question', urgency: 'low', title: 'Tidy the archive?', ...yes });
await page.waitForSelector('html[data-open="5"]', { timeout: 40000 });
check('the headline says what can’t wait, and the wave shows it', (await page.textContent('#title')) === 'One thing can’t wait.' && (await page.getAttribute('html', 'data-wave')) === 'urgent');
check('what can’t wait is first and large', (await page.getAttribute('.card.hero', 'data-ask')) === urgent.id);

const showing = (x) => page.waitForFunction((id) => location.hash === '#/ask/' + id && !document.querySelector('.celebrate'), x.id).then(() => true, () => false);
await page.click('.card.hero');
await page.waitForSelector('article.ask');
await page.waitForTimeout(500);
await page.click('button[data-primary]');
check('an answer brings up the next in line', await showing(a));
check('a second tap can’t answer it by mistake', await page.evaluate(() => document.querySelector('.dock-slot').inert));
await page.waitForTimeout(500);
await page.click('.more-next');
check('“more” passes it over', await showing(b));
await page.waitForTimeout(500);
await page.click('button[data-primary]');
check('the one passed over does not come straight back', await showing(c));
await page.waitForTimeout(500);
await page.click('button[data-primary]');
await page.waitForFunction(() => location.hash === '#/' || location.hash === '');
await page.waitForSelector('nav.tabs');
check('the line ends at the list, not at what can wait', (await page.locator(`.card[data-ask="${low.id}"]`).count()) === 1);
check('the one passed over still waits there', (await page.getAttribute('.card.hero', 'data-ask')) === a.id);

// A tap elsewhere while "Sent" shows wins over the next in line.
await page.click('.card.hero');
await page.waitForSelector('article.ask');
await page.waitForTimeout(500);
await page.click('button[data-primary]');
await page.waitForSelector('.celebrate');
await page.evaluate(() => { location.hash = '#/settings'; });
await page.waitForTimeout(2000);
check('going somewhere else during “Sent” is not undone', (await page.evaluate(() => location.hash)) === '#/settings');
await page.click('a[href="#/settings/agents"]');
await page.waitForTimeout(600);
await page.click('.back');
await page.waitForSelector('.profile');
await page.waitForTimeout(600);
check('back from a setting is Settings', (await page.evaluate(() => location.hash)) === '#/settings');

// The smallest iPhone, with the text at its largest.
const wideAsk = await putAsk({ kind: 'approval', topic: 'accounting/payments', title: 'Pay Northgrid Energy R 18 420.55 for November?', recommendation: { option: 'ok', reason: 'It matches' },
  answer: { type: 'choice', options: [{ id: 'ok', label: 'Approve the payment' }, { id: 'no', label: 'Pay a different amount', text: 'required' }] },
  action: { type: 'bank.payment', params: { from: 'Fernhill Main 0042', to: 'Northgrid Energy', reference: 'INV-2026-11-0931-WITH-A-LONG-TAIL' } } });
await page.setViewportSize({ width: 320, height: 568 });
for (const size of ['17px', '28px']) {
  for (const to of ['#/', '#/history', '#/ask/' + wideAsk.id, '#/settings', '#/settings/notifications', '#/settings/devices', '#/settings/agents', '#/settings/about']) {
    await page.evaluate(([h, s]) => { document.documentElement.style.fontSize = s; location.hash = h; }, [to, size]);
    await page.waitForTimeout(450);
    const out = await page.evaluate(() => [...document.querySelectorAll('#app h1, #app button, #app .cell, #app .card, #app td, #app .tabs a')]
      .filter((e) => e.offsetParent !== null || getComputedStyle(e).position === 'fixed')
      .filter((e) => { const r = e.getBoundingClientRect(); return r.width && (r.right > innerWidth + 1 || r.left < -1); }).map((e) => e.className + ':' + e.textContent.slice(0, 30)));
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}small-${size}-${to.replace(/\W+/g, '_').slice(0, 14)}.png` });
    check(`320 points, ${size} text, ${to.slice(0, 16)}: nothing cut off ${out.join(' | ')}`, out.length === 0);
    // The button says all it sends, a value shows in full, and no single word breaks in two.
    const cut = await page.evaluate(() => [...document.querySelectorAll('.btn-label, .value, h1, .cell-text > span:first-child')].filter((e) => {
      const r = document.createRange();
      r.selectNodeContents(e);
      return e.offsetParent && (e.scrollWidth > e.clientWidth + 1 && getComputedStyle(e).display !== 'inline' || e.scrollHeight > e.clientHeight + 6 && e.matches('.btn-label') || (!/\s/.test(e.textContent) && new Set([...r.getClientRects()].map((c) => Math.round(c.top))).size > 1));
    }).map((e) => e.textContent.slice(0, 30)));
    check(`320 points, ${size} text, ${to.slice(0, 16)}: every label whole ${cut.join(' | ')}`, cut.length === 0);
  }
}
await page.evaluate(() => { document.documentElement.style.fontSize = ''; location.hash = '#/settings/notifications'; });
await page.waitForSelector('form.delivery');
const barTitle = (y) => page.evaluate(async (to) => { window.scrollTo(0, to); await new Promise((r) => setTimeout(r, 400)); const t = document.querySelector('.nav-title'); return t.textContent + getComputedStyle(t).opacity; }, y);
check('a setting’s name moves into the bar when its title scrolls away, and back', (await barTitle(300)) === 'Notifications1' && (await barTitle(0)) === 'Notifications0');

// A wide screen: the list and the Ask side by side.
await page.setViewportSize({ width: 1180, height: 820 });
await page.evaluate(() => { location.hash = '#/'; });
await page.waitForSelector('.side .card');
await page.waitForTimeout(400);
await page.click('.side .card.hero');
await page.waitForSelector('.pane article.ask');
check('wide: the list stays beside the Ask, with it marked', (await page.locator('.side .card.on').count()) === 1);
const [side, dock] = await Promise.all(['.side', '.dock'].map((s) => page.locator(s).boundingBox()));
check('wide: the answer bar keeps off the list', dock.x >= side.x + side.width - 1);
await browser.close();
process.exit(ok ? 0 : 1);
