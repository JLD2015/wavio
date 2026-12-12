// Regression check: the approval screen shows an action's parameters exactly
// as signed. Keys that only differ in nesting, a dot or case look different,
// an empty object shows, and a bidi override can't reorder what you read.
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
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
await page.fill('#d', 'Params phone');
await page.click('button.go');
await page.click('button:has-text("Create a passkey"):not([disabled])');
await page.waitForSelector('nav.tabs');

const ap = await putAsk({ topic: 'accounting/bank', kind: 'approval', title: 'Pay the supplier?', urgency: 'normal',
  recommendation: { option: 'approve', reason: 'Invoice matches the order' },
  answer: { type: 'choice', options: [{ id: 'approve', label: 'Approve' }, { id: 'reject', label: 'Reject' }] },
  action: { type: 'bank.payment', params: { 'payee.iban': 'GB00 AAAA 1111', payee: { iban: 'GB00 BBBB 2222' }, amount: '100.00', Amount: '9100.00', limits: {}, reference: '‮00.0019' } } });
await page.goto(APP + '#/ask/' + ap.id);
await page.waitForSelector('.action table');
await page.waitForTimeout(200);
const rows = await page.$$eval('.action tr', (trs) => trs.map((tr) => [tr.querySelector('th').innerText, tr.querySelector('td').innerText]));
console.log(JSON.stringify(rows));
let ok = true;
const check = (name, v) => { console.log((v ? 'PASS ' : 'FAIL ') + name); ok &&= v; };
const keys = rows.map(([k]) => k);
check('every parameter has its own row', rows.length === 6);
check('no two rows read the same (nesting, dots)', new Set(keys).size === keys.length);
check('an empty object still shows', rows.some(([k, v]) => k === 'limits' && v === '{}'));
check('a bidi override is shown, not obeyed', rows.some(([k, v]) => k === 'reference' && v.includes('U+202E') && !v.includes('‮')));
check('keys keep their case', keys.includes('amount') && keys.includes('Amount'));
await browser.close();
process.exit(ok ? 0 : 1);
