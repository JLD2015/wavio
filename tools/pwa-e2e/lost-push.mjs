// Regression check: when notifications are allowed but the browser lost its
// push subscription (Safari drops one without a word), the app tries to
// subscribe again on launch and, where that needs a tap, says notifications
// stopped and offers to turn them back on. Turned off on purpose, it says
// nothing. Run on a fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch(process.env.CHANNEL ? { channel: process.env.CHANNEL } : {});
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
await ctx.grantPermissions(['notifications'], { origin: 'http://localhost:8443' });
// No subscription, and subscribing needs a tap (as on an iPhone): a launch's
// attempt fails, one from a tap works.
await ctx.addInitScript(() => {
  if (!self.PushManager) return;
  let sub = null;
  let tapped = false;
  addEventListener('click', (e) => { if (e.target.closest && e.target.closest('#status button')) tapped = true; }, true);
  PushManager.prototype.getSubscription = async () => sub;
  PushManager.prototype.subscribe = async () => {
    if (!tapped) throw new DOMException('needs a gesture', 'NotAllowedError');
    sub = { endpoint: 'https://push.example/sub/1', options: {}, toJSON: () => ({ endpoint: 'https://push.example/sub/1', keys: { p256dh: 'BMt3IKc46O8m0nflqbOcQGAMHvQQVExy4LtFelxEDGzmM3JyrR5QNmBoRl6LNRF6P40Fby2lMvibQk9lLXx0wvA', auth: '0998pBfpdxxUo1xdzVP0vg' } }), unsubscribe: async () => { sub = null; return true; } };
    return sub;
  };
});
const page = await ctx.newPage();
page.on('pageerror', (e) => console.log('pageerror:', e.message));
const cdp = await ctx.newCDPSession(page);
await cdp.send('WebAuthn.enable');
await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
await page.goto(APP);
await page.click('button:has-text("Sign in")');
await page.waitForURL(/oauth\/authorize/);
await page.fill('#a', 'sam@fernhill.example');
await page.fill('#p', 'pw-test-123456');
await page.fill('#d', 'Test phone');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');
// "What's new" opens once after the app starts: dismiss it.
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});

let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= v; };
const banner = () => page.locator('#status .banner:has-text("Notifications stopped")');

await page.reload();
await page.waitForSelector('nav.tabs');
await page.waitForTimeout(1500);
check('a lost subscription shows "Notifications stopped"', (await banner().count()) === 1);
await page.locator('#status button', { hasText: 'Turn on' }).click();
await page.waitForTimeout(1500);
check('a tap subscribes again and the banner goes', (await banner().count()) === 0);
const pushers = await page.evaluate(async () => {
  const { call } = await import('./js/api.js');
  return (await call('GET', '/pushers')).data.pushers.map((p) => p.url);
});
check('the new subscription is registered with the server', pushers.length === 1 && pushers[0] === 'https://push.example/sub/1');

// Turned off on purpose: no banner, and Settings offers to turn them on.
await page.evaluate(async () => { const push = await import('./js/push.js'); await push.disable(); });
await page.reload();
await page.waitForSelector('nav.tabs');
await page.waitForTimeout(1500);
check('turned off on purpose, nothing nags', (await banner().count()) === 0);
await page.goto(APP + '#/settings');
await page.waitForTimeout(1000);
check('Settings offers to turn them on', (await page.locator('button:has-text("Turn on")').count()) >= 1);
await browser.close();
process.exit(ok ? 0 : 1);
