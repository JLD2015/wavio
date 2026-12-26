// A critical Ask is pushed again and again until the person opens it. Opening
// it must tell the server so every time it starts again: a follow-up, one that
// was raised to critical after it was seen, and after a try without a network.
// Run on a fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
import { putAsk2, event } from './agent.mjs';
const { chromium } = createRequire(import.meta.url)('playwright');
const APP = 'http://localhost:8443/app/';
const V2 = { version: '2.0-draft' };
let failed = 0;
const check = (name, ok, got = '') => { console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(got))); if (!ok) failed++; };
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
const page = await ctx.newPage();
page.setDefaultTimeout(10000);
page.on('pageerror', (e) => check('no page error', false, e.message));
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
const primary = '.dock [data-primary]:visible';
const open = async (id, title) => { await page.goto(APP + '#/ask/' + id); await page.waitForSelector(`article.ask h1:has-text("${title}")`); };
const seen = [];
page.on('response', (r) => { const m = r.url().match(/asks\/([^/]+)\/seen$/); if (m && r.status() === 204) seen.push(m[1]); });
const times = async (id, n) => { for (let i = 0; i < 40 && seen.filter((x) => x === id).length < n; i++) await page.waitForTimeout(100); await page.waitForTimeout(400); return seen.filter((x) => x === id).length; };

const a = await putAsk2({ key: 'db', kind: 'question', urgency: 'critical', title: 'The database is full. Clear the logs?', answer: { type: 'text' } });
await open(a.id, 'The database is full');
check('opening a new one is reported', await times(a.id, 1) === 1, seen);
await page.fill('.answer textarea', 'Which logs?');
await page.click(primary);
await page.waitForSelector('.celebrate-title');
await page.goto(APP + '#/');
await event(a.id, { type: 'follow_up', title: 'The web server’s. Clear them?', answer: { type: 'text' } }, V2);
await open(a.id, 'The web server');
check('opening its follow-up is reported', await times(a.id, 2) === 2, seen);

const b = await putAsk2({ key: 'disk', kind: 'question', title: 'The disk is filling up. Add space?', answer: { type: 'text' } });
await open(b.id, 'The disk is filling');
check('opening an ordinary one is reported once', await times(b.id, 1) === 1, seen);
await event(b.id, { type: 'update', urgency: 'critical', title: 'The disk is almost full. Add space?' }, V2);
await page.waitForSelector('h1:has-text("almost full")', { timeout: 35000 });
check('one raised to critical on the screen is reported again', await times(b.id, 2) === 2, seen);

const c = await putAsk2({ key: 'mail', kind: 'alert', urgency: 'critical', title: 'Mail is down' });
await page.goto(APP + '#/');
await page.waitForSelector(`a[data-ask="${c.id}"]`);
await page.route('**/seen', (r) => r.abort());
await open(c.id, 'Mail is down');
await page.waitForTimeout(500);
await page.unroute('**/seen');
await event(c.id, { type: 'update', detail: 'Since 02:10' }, V2);
await page.waitForSelector('article details.detail', { timeout: 35000 });
check('a report that did not get through is made again', await times(c.id, 1) === 1, seen);
await browser.close();
process.exit(failed ? 1 : 0);
