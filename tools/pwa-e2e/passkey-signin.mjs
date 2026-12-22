// A passkey alone signs in: no address, no password, no names. Run against a
// fresh database, set up as in deploy/pwa/README.md (Testing locally).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { mkdirSync } from 'node:fs';
const shots = process.env.SHOTS || '/tmp/hilp-shots/';
mkdirSync(shots, { recursive: true });
const APP = 'http://localhost:8443/app/';
const ok = (c, m) => { if (!c) throw new Error(m); console.log('•', m); };

const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
const page = await ctx.newPage();
page.on('pageerror', (e) => { console.error('pageerror:', e.message); process.exitCode = 1; });
const cdp = await ctx.newCDPSession(page);
await cdp.send('WebAuthn.enable');
const { authenticatorId } = await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });
const deviceId = () => page.evaluate(async () => (await (await import('/app/js/db.js')).kv.get('identity')).device_id);
const endSession = () => page.evaluate(async () => (await import('/app/js/db.js')).kv.del('tokens'));
let navigated = false;
page.on('framenavigated', (f) => { if (/oauth\/authorize/.test(f.url())) navigated = true; });

// First device: the password, once.
await page.goto(APP);
await page.waitForSelector('button.primary:has-text("Sign in with passkey")');
ok(await page.locator('input').count() === 0, 'the first screen asks for nothing to be typed');
await page.screenshot({ path: shots + 'signin-1-passkey.png' });
await page.click('button:has-text("Use password")');
await page.waitForURL(/oauth\/authorize/);
ok(await page.locator('input:visible').count() === 2, 'the password page has two fields: address and password');
await page.screenshot({ path: shots + 'signin-2-password.png' });
await page.fill('#a', 'sam@fernhill.example');
await page.fill('#p', 'pw-test-123456');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});

// Sign out by hand, then back in with one tap.
navigated = false;
await page.goto(APP + '#/settings');
await page.click('button.danger:has-text("Sign out")');
await page.click('.sheet button.danger:has-text("Sign out")');
await page.waitForSelector('button:has-text("Sign in with passkey")');
await page.waitForTimeout(800);
ok(await page.locator('nav.tabs').count() === 0, 'after signing out by hand it waits for a tap');
await page.click('button:has-text("Sign in with passkey")');
await page.waitForSelector('nav.tabs');
ok(!navigated, 'one tap signs back in, with no other page');

// The session ends by itself: opening the app signs in with no tap at all,
// as the same device.
const before = await deviceId();
await endSession();
await page.reload();
await page.waitForSelector('nav.tabs');
ok(await deviceId() === before, 'an ended session comes back by itself, as the same device');

// Cancelled, then a passkey the server no longer accepts: say so, offer the password.
await cdp.send('WebAuthn.setUserVerified', { authenticatorId, isUserVerified: false });
await endSession();
await page.reload();
await page.waitForTimeout(1000);
ok(await page.locator('.banner.alert').count() === 0, 'a refused automatic prompt shows no error');
await page.click('button:has-text("Sign in with passkey"):not([disabled])');
await page.waitForSelector('text=No passkey was used');
await cdp.send('WebAuthn.setUserVerified', { authenticatorId, isUserVerified: true });
await page.click('button:has-text("Sign in with passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');
ok(true, 'after a cancelled prompt, a second try signs in');
await page.evaluate(async () => {
  const { call, get } = await import('/app/js/api.js');
  for (const p of (await get('/passkeys')).passkeys) if (p.status !== 'revoked') await call('DELETE', '/passkeys/' + p.credential_id);
});
await endSession();
await page.reload();
await page.waitForSelector('text=isn’t active on this server');
await page.screenshot({ path: shots + 'signin-3-revoked.png' });
ok(await page.locator('button:has-text("Use password")').isEnabled(), 'a revoked passkey says so and leaves the password');
await browser.close();
