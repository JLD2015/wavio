// End-to-end test of "What's new" (deploy/pwa/js/whats-new.js) against a local
// hilpd and tools/pwa-dev.mjs, set up as deploy/pwa/README.md (Testing) says:
// no file shows nothing; a new file shows once, as text; an empty list shows nothing.
import { createRequire } from 'node:module';
import { writeFileSync, rmSync, existsSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
const { chromium } = createRequire(import.meta.url)('playwright');
const APP = 'http://localhost:8443/app/';
const FILE = fileURLToPath(new URL('../../deploy/pwa/whats-new.json', import.meta.url));
const saved = existsSync(FILE) ? readFileSync(FILE) : null;
const log = (...a) => console.log('•', ...a);
const fail = (m) => { throw new Error(m); };

const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 } });
const page = await ctx.newPage();
page.on('pageerror', (e) => log('pageerror:', e.message));
const cdp = await ctx.newCDPSession(page);
await cdp.send('WebAuthn.enable');
await cdp.send('WebAuthn.addVirtualAuthenticator', { options: { protocol: 'ctap2', transport: 'internal', hasResidentKey: true, hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true } });

const sheetShown = async () => { await page.waitForTimeout(1500); return page.locator('.sheet-wrap .whats-new').count(); };
try {
  if (saved) rmSync(FILE);
  await page.goto(APP);
  await page.click('button:has-text("Sign in")');
  await page.waitForURL(/oauth\/authorize/);
  await page.fill('#a', 'sam@fernhill.example');
  await page.fill('#p', 'pw-test-123456');
  await page.fill('#d', 'Whats-new phone');
  await page.click('button.go');
  await page.waitForSelector('text=Protect your approvals');
  await page.click('button:has-text("Create a passkey"):not([disabled])');
  await page.waitForSelector('nav.tabs');
  if (await sheetShown()) fail('a sheet showed with no whats-new.json');
  log('no file: nothing shown');

  writeFileSync(FILE, JSON.stringify({ id: 'test-1', date: new Date().toISOString().slice(0, 10), title: 'Fixed this week',
    items: [{ title: 'Approvals no longer time out offline', detail: 'The outbox now retries <img src=x onerror=alert(1)>' }, { title: 'Second fix' }] }));
  await page.reload(); await page.waitForSelector('nav.tabs');
  if (!(await sheetShown())) fail('the sheet did not show for a new file');
  const text = await page.textContent('.sheet-wrap');
  if (!text.includes('Approvals no longer time out offline') || !text.includes('<img src=x onerror=alert(1)>')) fail('sheet text wrong: ' + text);
  if (await page.locator('.sheet-wrap img').count()) fail('detail was rendered as HTML');
  const label = await page.getAttribute('.sheet', 'aria-label');
  if (label !== 'Fixed this week') fail('VoiceOver reads "' + label + '", the sheet says "Fixed this week"');
  await page.screenshot({ path: '/tmp/whats-new.png' });
  await page.click('.sheet-wrap button:has-text("Got it")');
  log('new file: shown once, as text');

  await page.reload(); await page.waitForSelector('nav.tabs');
  if (await sheetShown()) fail('the sheet showed again for a file already seen');
  log('seen: not shown again');

  writeFileSync(FILE, JSON.stringify({ id: 'test-2', items: [] }));
  await page.reload(); await page.waitForSelector('nav.tabs');
  if (await sheetShown()) fail('a sheet showed for an empty list');
  log('empty list: nothing shown');
  console.log('PASS');
} finally {
  if (saved) writeFileSync(FILE, saved); else rmSync(FILE, { force: true });
  await browser.close();
}
