// Regression check: coming back on screen always syncs afresh. iOS can suspend
// the app with a long-poll open and never say the page was hidden; that
// request then hangs on a dead connection, and the inbox stayed empty or old
// until the app was reloaded. Here the long-poll in flight never answers, an
// Ask arrives, and the page comes back on screen. Run on a fresh database
// (deploy/pwa/README.md), outside quiet hours.
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk2 } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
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
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});
await page.waitForTimeout(1500);

let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= v; };

// From now on, the first long-poll hangs for good, as on a dead connection.
let hung = 0;
await page.route(/\/client\/v1\/sync\?/, (route) => { if (!hung++) return; route.continue(); });
// A push restarts the sync; its long-poll is the one that hangs.
await page.evaluate(() => navigator.serviceWorker.dispatchEvent(new MessageEvent('message', { data: { type: 'push' } })));
await page.waitForTimeout(1000);
const q = await putAsk2({ key: 'personal/resume', topic: 'personal/inbox', title: 'Keep the 10:00 meeting?' });
await page.waitForTimeout(3000);
check('the hung long-poll shows nothing new (the bug\'s setup)', (await page.locator(`a[href="#/ask/${q.id}"]`).count()) === 0);
await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
check('back on screen, the new Ask shows without a reload', await page.waitForSelector(`a[href="#/ask/${q.id}"]`, { timeout: 8000 }).then(() => true, () => false));
await browser.close();
process.exit(ok ? 0 : 1);
