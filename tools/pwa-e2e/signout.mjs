// Signing out: an answer that was not sent yet waits on the device for the
// person who gave it, and goes out when they sign in again. Everything else is
// gone from the screen. Run on a fresh database (deploy/pwa/README.md).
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
const state = async (id) => (await (await fetch('http://127.0.0.1:8080/agent/v1/asks/' + id, { headers: { Authorization: 'Bearer ' + process.env.AGENT_TOKEN, 'HILP-Version': V2.version } })).json());
const signOut = async () => { await page.goto(APP + '#/settings'); await page.click('button:has-text("Sign out")'); await page.click('.sheet button:has-text("Sign out")'); await page.waitForSelector('button:has-text("Sign in with passkey")'); };
const signIn = async () => { await page.click('button:has-text("Sign in with passkey")'); await page.waitForSelector('nav.tabs'); };

const old = await putAsk2({ key: 'old', kind: 'notice', title: 'The backup of last month is done' });
await page.waitForSelector(`a[data-ask="${old.id}"]`);
await event(old.id, { type: 'withdraw', reason: 'Old news' }, V2);
const q = await putAsk2({ key: 'q', kind: 'question', title: 'Keep the staging site?', answer: { type: 'text' } });
await open(q.id, 'Keep the staging site');
await page.route('**/responses/**', (r) => r.abort());
await page.fill('.answer textarea', 'Until March');
await page.click(primary);
await page.waitForSelector('.celebrate-title:has-text("Not sent yet")');
await page.goto(APP + '#/history');
await page.click('button:has-text("Load older")');
await page.waitForSelector(`a[data-ask="${old.id}"]`);
await signOut();
await page.unroute('**/responses/**');
check('the answer did not go out', !(await state(q.id)).response);
const kept = await page.evaluate(() => new Promise((done) => { const r = indexedDB.open('hilp', 1); r.onsuccess = () => { const s = r.result.transaction(['asks', 'outbox']); const n = {}; for (const k of ['asks', 'outbox']) s.objectStore(k).count().onsuccess = (e) => { n[k] = e.target.result; }; s.oncomplete = () => { r.result.close(); done(n); }; }; }));
check('no Ask and no answer is in use while signed out', kept.asks === 0 && kept.outbox === 0, kept);

// Someone signs in on the same page: what was loaded before is not theirs.
await page.route('**/client/v1/sync**', (r) => r.abort());
await signIn();
await page.goto(APP + '#/history');
await page.waitForTimeout(600);
check('what was loaded before signing out is off the screen', await page.locator(`a[data-ask="${old.id}"]`).count() === 0);
await page.unroute('**/client/v1/sync**');
await page.reload();
let a;
for (let i = 0; i < 60; i++) { a = await state(q.id); if (a.state === 'answered') break; await page.waitForTimeout(150); }
check('the kept answer goes out after signing in again', a.response && a.response.value.text === 'Until March', a.state);

// A session that ended by itself leaves everything in place. If someone else
// signs in then, they get none of it, and none of it goes out in their name.
await page.evaluate(() => new Promise((done) => { const r = indexedDB.open('hilp', 1); r.onsuccess = () => { const s = r.result.transaction(['kv', 'asks', 'outbox'], 'readwrite');
  s.objectStore('kv').put({ principal: 'kim@fernhill.example', device_id: 'dev_kim' }, 'identity'); s.objectStore('kv').delete('tokens');
  s.objectStore('asks').put({ id: 'kims', state: 'seen', title: 'For Kim', kind: 'question', agent: 'x@fernhill.example', urgency: 'normal', created: new Date().toISOString() });
  s.objectStore('outbox').put({ rid: 'kims', ask: 'kims', title: 'For Kim', path: '/asks/kims/responses/kims', body: '{}', state: 'waiting' });
  s.oncomplete = () => { r.result.close(); done(); }; }; }));
await page.reload();
await Promise.race([page.waitForSelector('nav.tabs'), page.waitForSelector('button:has-text("Sign in with passkey")').then(() => signIn().catch(() => page.waitForSelector('nav.tabs')))]);
await page.waitForTimeout(1500);
const left = await page.evaluate(() => new Promise((done) => { const r = indexedDB.open('hilp', 1); r.onsuccess = () => { const s = r.result.transaction(['kv', 'asks', 'outbox']); const n = {};
  s.objectStore('kv').get('identity').onsuccess = (e) => { n.who = e.target.result.principal; }; s.objectStore('kv').get('left:kim@fernhill.example').onsuccess = (e) => { n.left = (e.target.result || []).length; };
  s.objectStore('asks').get('kims').onsuccess = (e) => { n.ask = !!e.target.result; }; s.objectStore('outbox').count().onsuccess = (e) => { n.outbox = e.target.result; };
  s.oncomplete = () => { r.result.close(); done(n); }; }; }));
check('someone else signing in gets none of it, and the answer waits for its owner', left.who === 'sam@fernhill.example' && left.left === 1 && !left.ask && left.outbox === 0, left);
await browser.close();
process.exit(failed ? 1 : 0);
