// Regression check: an Ask you answered shows in History at once, before
// the agent resolves it, and stays there once it is resolved.
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk, event } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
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

const q = await putAsk({ kind: 'question', topic: 'personal/inbox', title: 'Keep the 10:00 meeting?', recommendation: { value: true, reason: 'Nothing clashes' }, answer: { type: 'confirm' } });
await page.waitForSelector(`a[href="#/ask/${q.id}"]`, { timeout: 40000 });
await page.goto(APP + '#/ask/' + q.id);
await page.waitForSelector('article.ask');
await page.waitForTimeout(200);
await page.click('button[data-primary]');
await page.waitForTimeout(2000);
const inHistory = async () => {
  await page.goto(APP + '#/history');
  await page.waitForTimeout(800);
  return page.locator(`.lists a[href="#/ask/${q.id}"]`).count();
};
let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= v; };
check('answered Ask shows in History before the agent resolves it', (await inHistory()) === 1);
await event(q.id, { type: 'resolve', text: 'Kept' });
await page.waitForTimeout(2000);
check('resolved Ask still shows in History, once', (await inHistory()) === 1);
await browser.close();
process.exit(ok ? 0 : 1);
