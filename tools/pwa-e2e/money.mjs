// Regression check: an amount shows every decimal the agent gave. 1000.5 JPY
// (a currency with no minor unit) used to show as ¥1,001.
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'en-US' });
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
await page.fill('#d', 'Money phone');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');

let ok = true;
const check = (name, v, got) => { console.log((v ? 'PASS ' : 'FAIL ') + name + ' (' + got + ')'); ok &&= v; };
for (const [amount, currency, want] of [['1000.5', 'JPY', '¥1,000.5'], ['18500.125', 'ZAR', '18,500.125'], ['18500.00', 'ZAR', '18,500.00']]) {
  const a = await putAsk({ topic: 'property/deals', kind: 'question', title: 'Offer ' + amount + ' ' + currency + '?',
    recommendation: { value: { amount, currency }, reason: 'Market median' }, answer: { type: 'amount', currency } });
  await page.goto(APP + '#/ask/' + a.id);
  await page.waitForSelector('.rec');
  await page.waitForTimeout(200);
  const got = (await page.textContent('.rec')).replace(/\s+/g, ' ');
  check(amount + ' ' + currency + ' keeps its decimals', got.replace(/[\u00a0\u202f]/g, ' ').includes(want), got);
}
await browser.close();
process.exit(ok ? 0 : 1);
