// An answer means what was typed and reads as it was given, on a phone set to
// South Africa, whose keypad types a comma: "19250,50" once went as 1925050.
// Dates and forms read in words, and every choice looks like one. Run on a
// fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
import { putAsk } from './agent.mjs';
const APP = 'http://localhost:8443/app/';
const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, locale: 'en-ZA', timezoneId: 'Africa/Johannesburg' });
const page = await ctx.newPage();
let ok = true;
const check = (name, v, got = '') => { console.log((v ? 'PASS ' : 'FAIL ') + name + (v ? '' : ' (' + got + ')')); ok &&= !!v; };
page.on('pageerror', (e) => check('no page error: ' + e.message, false));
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

const plain = (t) => t.replace(/\s/g, ' ').trim();
const primary = 'button[data-primary]:not([hidden])';
const open = async (a) => { await page.goto(APP + '#/ask/' + a.id); await page.waitForSelector('article.ask'); await page.waitForTimeout(250); };
const sent = async (a) => (await (await fetch('http://127.0.0.1:8080/agent/v1/asks/' + a.id, { headers: { Authorization: 'Bearer ' + process.env.AGENT_TOKEN, 'HILP-Version': '2027-01' } })).json()).responses?.at(-1)?.value;
const answer = async (a) => { await page.click(primary); await page.waitForTimeout(1500); await open(a); return sent(a); };
const said = async () => plain(await page.textContent('.e-answered .event-value'));
const ask = (title, answer, recommendation) => putAsk({ kind: 'question', topic: 'property/deals', title, answer, recommendation: { reason: 'It fits', ...recommendation } });

// Amounts: what is sent, and what the button says before it is.
const rent = (amount) => ask('What rent should we offer?', { type: 'amount', currency: 'ZAR' }, { value: { amount, currency: 'ZAR' } });
const a = await rent('18500.00');
await open(a);
check('the suggested amount uses the phone’s decimal mark', (await page.inputValue('.hero-input')) === '18500,00', await page.inputValue('.hero-input'));
for (const [typed, want] of [['18 500,50', 'Send R 18 500,50'], ['18500.50', 'Send R 18 500,50'], ['1,250', 'Send R 1 250,00'], ['1.250,75', 'Send R 1 250,75'], ['1,2,3', 'Send'], ['', 'Send']]) {
  await page.fill('.hero-input', typed);
  const got = plain(await page.textContent(primary));
  check(`“${typed}” reads as “${want}”`, got === want, got);
}
await page.fill('.hero-input', '19250,50');
let v = await answer(a);
check('a comma is a decimal mark in what is sent', v?.amount === '19250.50', JSON.stringify(v));
const b = await rent('1.125');
await open(b);
v = await answer(b);
check('an amount left as suggested goes back as it was', v?.amount === '1.125', JSON.stringify(v));

// Dates and forms, in words.
const d = await ask('When should the lease start?', { type: 'date' }, { value: '2027-02-01' });
await open(d);
check('a suggested date reads as a date', /Feb/.test(await page.textContent('.rec-value')), await page.textContent('.rec-value'));
v = await answer(d);
check('the date sent is the plain one', v?.date === '2027-02-01', JSON.stringify(v));
check('the date given reads as a date', /Feb/.test(await said()), await said());
const f = await ask('Which dates suit you?', { type: 'form', schema: { type: 'object', properties: { from: { type: 'string', format: 'date', title: 'From', default: '2027-01-12' }, nights: { type: 'integer', title: 'Nights', default: 3 }, hotel: { type: 'string', title: 'Hotel', enum: ['a', 'b'], enumNames: ['Saxon', 'Hyatt'], default: 'b' }, car: { type: 'boolean', title: 'Hire a car' } }, required: ['from'] } });
await open(f);
v = await answer(f);
check('the form sends its plain values', v?.fields?.hotel === 'b' && v.fields.car === false, JSON.stringify(v));
check('the form given reads in its own words', /^From: \d+ Jan 2027, Nights: 3, Hotel: Hyatt, Hire a car: No$/.test(await said()), await said());

const m = await ask('Which updates?', { type: 'multi', options: [{ id: 'k', label: 'Kernel' }, { id: 'p', label: 'PostgreSQL' }] }, { option: 'k' });
await open(m);
const fill = await page.locator('.check-option').last().evaluate((e) => getComputedStyle(e).backgroundColor);
check('each choice of several has its own surface', fill !== 'rgba(0, 0, 0, 0)', fill);
await browser.close();
process.exit(ok ? 0 : 1);
