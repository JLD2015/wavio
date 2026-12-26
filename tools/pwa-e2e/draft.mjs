// An agent may change its Ask while the person is answering it. The new text
// comes up at once, and what they typed and chose is still there. Run on a
// fresh database (deploy/pwa/README.md).
import { createRequire } from 'node:module';
import { putAsk, putAsk2, event } from './agent.mjs';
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
const changed = async (id, title, as = V2) => { await event(id, { type: 'update', title }, as); await page.waitForSelector(`article.ask h1:has-text("${title}")`, { timeout: 35000 }); await page.waitForTimeout(200); };
const note = () => page.locator('.banner:has-text("This changed while you were answering")').count();
const choice = { type: 'choice', options: [{ id: 'now', label: 'Now' }, { id: 'later', label: 'Tonight' }] };

let q = await putAsk2({ key: 't', kind: 'question', title: 'Which day suits you?', answer: { type: 'text' } });
await open(q.id, 'Which day suits you');
await changed(q.id, 'Which day in January suits you?');
check('nothing typed: no word about a change', await note() === 0);
await page.click('.answer textarea');
await page.keyboard.type('Sunday the 10th');
await changed(q.id, 'Which day in February suits you?');
check('a typed answer is still there', await page.inputValue('.answer textarea') === 'Sunday the 10th', await page.inputValue('.answer textarea'));
check('and the person is told what changed', await note() === 1);
await page.keyboard.type(', early');
check('typing goes on where it was', await page.inputValue('.answer textarea') === 'Sunday the 10th, early', await page.inputValue('.answer textarea'));

q = await putAsk2({ key: 'c', kind: 'question', title: 'Restart it now?', answer: choice, recommendation: { option: 'now', reason: 'Quick' } });
await open(q.id, 'Restart it now');
await page.click('.option:has-text("Tonight")');
await page.click('button:has-text("Add a note")');
await page.fill('textarea.note:visible', 'After the backup');
await page.click('button:has-text("From now on")');
await page.fill('.standing textarea', 'Restart at night');
await changed(q.id, 'Restart it now, and lose the cache?');
check('the choice, the note and the wish are still there', await page.locator('.option-wrap.on').getAttribute('data-id') === 'later'
  && await page.locator('textarea.note').inputValue() === 'After the backup' && await page.locator('textarea.note').isVisible()
  && await page.locator('.standing textarea').inputValue() === 'Restart at night' && await page.locator('.standing textarea').isVisible());
await page.click('.option:has-text("Something else")');
await page.fill('.own-text', 'Ask Sam first');
await changed(q.id, 'Restart it now, and lose the whole cache?');
check('so are their own words', await page.inputValue('.own-text') === 'Ask Sam first' && await page.locator('.option-wrap.on').getAttribute('data-id') === 'own' || await page.inputValue('.own-text:visible') === 'Ask Sam first');

q = await putAsk({ kind: 'question', title: 'When, and how long?', recommendation: { reason: 'You know best' }, answer: { type: 'form', schema: { type: 'object', properties: { nights: { type: 'integer', title: 'Nights', minimum: 1 }, why: { type: 'string', title: 'Why', maxLength: 500 } }, required: ['nights', 'why'] } } });
await open(q.id, 'When, and how long');
await page.fill('.schema input', '3');
await changed(q.id, 'When, and for how long?', {});
check('a form that is half filled in keeps its fields', await page.inputValue('.schema input') === '3', await page.inputValue('.schema input'));
await page.fill('.schema textarea', 'The children are at school');
await changed(q.id, 'From when, and for how long?', {});
check('and its long text', await page.inputValue('.schema textarea') === 'The children are at school' && await page.inputValue('.schema input') === '3', await page.inputValue('.schema textarea'));

q = await putAsk2({ key: 'm', kind: 'question', title: 'What rent for Unit 4?', recommendation: { value: { amount: '18500.00', currency: 'ZAR' }, reason: 'Median' }, answer: { type: 'amount', currency: 'ZAR' } });
await open(q.id, 'What rent for Unit 4');
await page.fill('.hero-input', '19250.50');
await changed(q.id, 'What rent for Unit 4 from March?');
check('an amount stays, and the button says it', (await page.inputValue('.hero-input')).replace(',', '.') === '19250.50' && /19.250.50/.test(await page.textContent(primary)), await page.textContent(primary));

q = await putAsk2({ key: 'a', kind: 'approval', mode: 'live', title: 'Pay Northgrid Energy?', recommendation: { outcome: 'approved', reason: 'Due' }, expires: new Date(Date.now() + 20 * 3600e3).toISOString().replace(/\.\d+/, ''), action: { type: 'bank.payment', params: { to: 'Northgrid Energy' } } });
await open(q.id, 'Pay Northgrid Energy');
await page.click('button:has-text("Ask for a change")');
await page.fill('.answer textarea', 'Pay half');
await changed(q.id, 'Pay Northgrid Energy in full?');
check('words on an approval stay, and still withhold the yes', await page.inputValue('.answer textarea') === 'Pay half' && (await page.textContent(primary)).includes('Send as a change'));

// And a sent answer is what was typed, at the revision that is on the screen.
await page.click(primary);
await page.waitForSelector('.celebrate-title');
const r = (await (await fetch('http://127.0.0.1:8080/agent/v1/asks/' + q.id, { headers: { Authorization: 'Bearer ' + process.env.AGENT_TOKEN, 'HILP-Version': V2.version } })).json()).response;
check('sending it works at once', r && r.outcome === 'other' && r.note === 'Pay half' && r.revision === 2, r);
await browser.close();
process.exit(failed ? 1 : 0);
