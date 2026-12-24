// Regression check: when an agent withdraws an Ask, its notification is
// replaced by a quiet "No longer needed" one (the "closed" push, delivered
// here through DevTools, as a browser's push service would). The service
// worker must leave the replacement on screen: Safari revokes the push
// subscription of a site whose pushes end with no notification showing. The
// app closes it some seconds later while it is open, or else when it opens. The Ask leaves the inbox, and History shows
// who withdrew it and why. Run on a fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk, event } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch(process.env.CHANNEL ? { channel: process.env.CHANNEL } : {});
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
await ctx.grantPermissions(['notifications'], { origin: 'http://localhost:8443' });
const page = await ctx.newPage();
page.on('pageerror', (e) => console.log('pageerror:', e.message));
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

let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= v; };

const q = await putAsk({ kind: 'question', topic: 'personal/inbox', title: 'Reply to Anna about Friday?', recommendation: { value: true, reason: 'She asked twice' }, answer: { type: 'confirm' } });
await page.waitForSelector(`a[href="#/ask/${q.id}"]`, { timeout: 40000 });

// The notification the "ask" push would have shown.
const shown = (tag) => page.evaluate(async (tag) => (await (await navigator.serviceWorker.ready).getNotifications({ tag })).map((n) => ({ body: n.body, closed: !!(n.data && n.data.closed) })), tag);
const notes = async () => (await shown(q.id)).length;
await page.evaluate(async (tag) => (await navigator.serviceWorker.ready).showNotification('Mira (personal)', { body: 'Reply to Anna about Friday?', tag, data: { ask: tag } }), q.id);
check('notification shown for the Ask', (await notes()) === 1);

await event(q.id, { type: 'withdraw', reason: 'You replied to Anna yourself at 06:40' });

// Deliver the server's "closed" push to the service worker.
const sw = await ctx.newCDPSession(page);
await sw.send('ServiceWorker.enable');
const regId = await new Promise((resolve) => {
  sw.on('ServiceWorker.workerRegistrationUpdated', (e) => { const r = e.registrations.find((x) => x.scopeURL.startsWith(APP)); if (r) resolve(r.registrationId); });
});
await sw.send('ServiceWorker.deliverPushMessage', { origin: 'http://localhost:8443', registrationId: regId, data: JSON.stringify({ event: 'closed', ask: q.id, urgency: 'low', counts: { open: 0 }, agent: 'Mira (personal)', title: 'Reply to Anna about Friday?' }) });
// Whichever comes first, the sync or the push, the notice shows, stays up for
// some seconds, and then the open app takes it away.
await page.waitForTimeout(2500);
const early = await shown(q.id);
check('the notice that the Ask was withdrawn stays up at first', early.length === 1 && early[0].closed);
await page.waitForTimeout(4500);
check('with the app open, the withdrawn Ask\'s notification goes', (await notes()) === 0);

// Each push restarts the sync: the one before it must end.
const polls = new Set();
page.on('request', (r) => { if (/\/sync\?.*timeout=30/.test(r.url())) polls.add(r); });
page.on('requestfinished', (r) => polls.delete(r));
page.on('requestfailed', (r) => polls.delete(r));
for (let i = 0; i < 6; i++) {
  await sw.send('ServiceWorker.deliverPushMessage', { origin: 'http://localhost:8443', registrationId: regId, data: JSON.stringify({ event: 'closed', ask: '01JTESTRESTARTSTHESYNC' + i, urgency: 'low', counts: { open: 0 } }) });
  await page.waitForTimeout(300);
}
await page.waitForTimeout(700);
check('one sync is left running after several pushes (' + polls.size + ')', polls.size === 1);

// The service worker on its own, for a notification the app knows nothing
// about (as when the app is closed): replaced, and left on screen.
const other = '01JTESTNOTKNOWNTOTHEAPP0000';
const other2 = '01JTESTNOTKNOWNTOTHEAPP0001';
for (const tag of [other, other2]) await page.evaluate(async (tag) => (await navigator.serviceWorker.ready).showNotification('Mira', { body: 'x', tag }), tag);
await sw.send('ServiceWorker.deliverPushMessage', { origin: 'http://localhost:8443', registrationId: regId, data: JSON.stringify({ event: 'closed', ask: other, urgency: 'low', counts: { open: 0 }, agent: 'Mira (personal)', title: 'Reply to Anna about Friday?' }) });
await sw.send('ServiceWorker.deliverPushMessage', { origin: 'http://localhost:8443', registrationId: regId, data: JSON.stringify({ event: 'closed', ask: other2, urgency: 'low', counts: { open: 0 } }) });
await page.waitForTimeout(2000);
let after = await shown(other);
check('the closed push replaces the notification and leaves one showing', after.length === 1 && after[0].closed && /^No longer needed: Reply to Anna/.test(after[0].body));
after = await shown(other2);
check('a closed push with no preview still leaves a notification showing', after.length === 1 && after[0].closed && after[0].body === 'No longer needed. Nothing to do.');

// Opening the app takes the replacements away.
await page.reload();
await page.waitForSelector('nav.tabs');
await page.waitForTimeout(6000);
check('opening the app closes the "No longer needed" notifications', (await shown(other)).length === 0 && (await shown(other2)).length === 0);

await page.goto(APP + '#/');
await page.waitForTimeout(1500);
check('withdrawn Ask left the inbox', (await page.locator(`a[href="#/ask/${q.id}"]`).count()) === 0);
await page.goto(APP + '#/ask/' + q.id);
await page.waitForSelector('article.ask');
const text = await page.textContent('article.ask');
check('the Ask shows who withdrew it and why', /Withdrawn by/.test(text) && text.includes('You replied to Anna yourself'));
await page.screenshot({ path: (process.env.SHOTS || '/tmp/') + 'withdrawn.png' });
await browser.close();
process.exit(ok ? 0 : 1);
