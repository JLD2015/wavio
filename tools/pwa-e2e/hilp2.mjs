// End-to-end test of HILP 2.0: the app against a local hilpd, with an agent
// that uses ops/tools/wavio.py. On a fresh database (deploy/pwa/README.md,
// Testing locally).
import { createRequire } from 'node:module';
import { spawnSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
const { chromium } = createRequire(import.meta.url)('playwright');
const shots = process.env.SHOTS || '/tmp/hilp-shots/';
mkdirSync(shots, { recursive: true });
const APP = 'http://localhost:8443/app/';
let failed = 0;
const check = (name, ok, got = '') => { console.log((ok ? 'PASS ' : 'FAIL ') + name + (ok ? '' : ' ' + JSON.stringify(got))); if (!ok) failed++; };

// The agent, by its helper. want is the exit status.
function agent(args, body, want = 0) {
  const r = spawnSync('python3', [process.env.WAVIO_PY || 'ops/tools/wavio.py', ...args], { input: body ? JSON.stringify(body) : '', encoding: 'utf8',
    env: { ...process.env, WAVIO_URL: 'http://127.0.0.1:8080', WAVIO_TOKEN: process.env.AGENT_TOKEN } });
  if (r.status !== want) throw new Error(`wavio.py ${args.join(' ')}: exit ${r.status}, want ${want}: ${r.stdout}${r.stderr}`);
  return JSON.parse(r.stdout);
}
const hours = (n) => new Date(Date.now() + n * 3600e3).toISOString().replace(/\.\d+/, '');

const browser = await chromium.launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 2 });
const page = await ctx.newPage();
page.setDefaultTimeout(12000);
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
await page.locator('.sheet-wrap .whats-new').waitFor({ timeout: 3000 }).then(() => page.screenshot({ path: shots + '20-whats-new.png' })).then(() => page.click('.sheet-wrap button:has-text("Got it")'), () => {});

const primary = '.dock [data-primary]:visible';
const label = async () => (await page.textContent(primary)).trim();
const shot = (n) => page.screenshot({ path: shots + n + '.png' });
const list = async () => { await page.goto(APP + '#/'); await page.waitForSelector('nav.tabs'); };
const open = async (id, title) => { await page.goto(APP + '#/ask/' + id); await page.waitForSelector(`article.ask h1:has-text("${title}")`); };
const until = async (id, state) => { for (let i = 0; i < 40; i++) { const a = agent(['get', id]); if (a.state === state) return a; await page.waitForTimeout(150); } throw new Error(id + ' is not ' + state); };

// ---- An approval ----
const params = { to: 'Northgrid Energy', amount: '18420.55 USD', reference: 'INV-0931', account: '…4471', due: '2026-12-15', memo: 'November', entity: 'Fernhill Ltd', approver: 'finance', batch: 'B-20', splits: ['Unit 4', 'Unit 5\u202E'] };
const pay = (key, extra) => ({ key, kind: 'approval', mode: 'live', topic: 'finance/payments', title: 'Pay Northgrid Energy for November?', detail: 'Invoice attached to the mail of 1 December.',
  facts: [{ text: 'The invoice matches the meter readings', source: 'Invoice INV-0931' }], recommendation: { outcome: 'approved', reason: 'Complete, and due on the 15th' },
  expires: hours(30), action: { type: 'bank.payment', params }, ...extra });
const P = ['--type', 'bank.payment', '--params', JSON.stringify(params)];
const ap = agent(['ask', '-'], pay('pay/1'));
check('asking again with the same key lands on the same Ask', agent(['ask', '-'], pay('pay/1')).id === ap.id);
await page.waitForSelector('html[data-open="1"]');
await shot('21-list');
await open(ap.id, 'Pay Northgrid');
await shot('22-approval');
check('the app words the button', (await label()).startsWith('Approve with'), await label());
check('Approve waits until every line was on the screen', await page.locator(primary).evaluate((b) => b.classList.contains('idle')));
await page.click(primary);
await page.waitForSelector('.toast:has-text("every line")');
check('nothing was sent', agent(['get', ap.id]).state !== 'answered');
await page.locator('.action tr').last().scrollIntoViewIfNeeded();
for (const tr of await page.locator('.action tr').all()) { await tr.evaluate((e) => e.scrollIntoView({ block: 'center' })); await page.waitForTimeout(60); }
check('and works once it was', !(await page.locator(primary).evaluate((b) => b.classList.contains('idle'))));
check('a direction mark in a list is shown, not obeyed', (await page.textContent('.action table')).includes('U+202E'));
check('without an answer it does nothing', (await page.textContent('article footer')).includes('does nothing'));
await page.click('button:has-text("Ask for a change")');
await page.fill('.answer textarea', 'Pay half now');
check('words turn the button into a change', await label() === 'Send as a change', await label());
check('and it says nothing is approved', await page.isVisible('.nothing'));
await page.waitForTimeout(150);
await shot('23-change');
await page.click(primary);
let a = await until(ap.id, 'answered');
check('the change goes back with its words', a.response.outcome === 'other' && a.response.note === 'Pay half now', a.response);
agent(['use', ap.id, '--response', a.response.id, ...P], null, 1);
agent(['follow-up', ap.id, '-'], { detail: 'They don’t take half: the contract says in full.' });
await page.waitForSelector('html[data-open="1"]');
await open(ap.id, 'Pay Northgrid');
await page.waitForSelector('text=They don’t take half');
await page.waitForTimeout(1300);
await shot('24-came-back');
const seeAll = async () => { for (const tr of await page.locator('.action tr').all()) { await tr.evaluate((e) => e.scrollIntoView({ block: 'center' })); await page.waitForTimeout(60); } };
await seeAll();
await page.click(primary);
await page.waitForSelector('.celebrate-title:has-text("Approved")');
a = await until(ap.id, 'answered');
check('approved and signed', a.response.outcome === 'approved', a.response);

// Change the mind, and back again.
await open(ap.id, 'Pay Northgrid');
await page.click('button:has-text("Change my answer")');
await page.waitForSelector('button:has-text("Decline")');
check('no second Approve on an approved one', !(await page.isVisible('.dock [data-primary]')));
await shot('25-change-answer');
await page.click('.dock button:has-text("Decline")');
await page.waitForSelector('.sheet');
await page.click('.sheet button:has-text("From now on")');
await page.fill('.sheet .standing textarea', 'Never pay Northgrid before the 14th');
await page.waitForTimeout(300);
await shot('26-decline');
await page.click('.sheet [data-sheet-primary]');
await page.waitForFunction(() => !document.querySelector('.sheet-wrap'));
for (let i = 0; i < 40 && a.response.outcome !== 'declined'; i++) { await page.waitForTimeout(150); a = agent(['get', ap.id]); }
check('the new answer replaces the old one', a.response.outcome === 'declined' && a.always === 'Never pay Northgrid before the 14th', a.response);
agent(['use', ap.id, '--response', a.response.id, ...P], null, 1);
agent(['resolve', ap.id, '--text', 'Not paid', '--result', 'not_done'], null, 1); // the wish needs an answer
agent(['resolve', ap.id, '--text', 'Not paid', '--result', 'not_done', '--rule-kept', 'Northgrid: not before the 14th']);

// Approve one, use it once.
const ap2 = agent(['ask', '-'], pay('pay/2', { title: 'Pay Northgrid for December?' }));
await page.waitForSelector('html[data-open="1"]', { state: 'attached' });
await open(ap2.id, 'for December');
await seeAll();
await page.click(primary);
a = await until(ap2.id, 'answered');
agent(['use', ap2.id, '--response', a.response.id, '--type', 'bank.payment', '--params', '{"to": "Someone else"}'], null, 1);
check('used once', agent(['use', ap2.id, '--response', a.response.id, ...P]).act === true);
check('and only once', agent(['use', ap2.id, '--response', a.response.id, ...P], null, 3).act === false);
{ const { keys } = await (await fetch('http://127.0.0.1:8080/agent/v1/principals/sam@fernhill.example/keys', { headers: { Authorization: 'Bearer ' + process.env.AGENT_TOKEN, 'HILP-Version': '2.0-draft' } })).json();
  const pins = { rp_id: 'localhost', origin: 'http://localhost:8443', agent: 'otto.server@fernhill.example', principal: 'sam@fernhill.example', key_ids: [keys[0].key_id] };
  writeFileSync(shots + 'pins.json', JSON.stringify(pins));
  check('the signature stands by itself', agent(['check', ap2.id, '--pins', shots + 'pins.json', ...P]).ok === true);
  writeFileSync(shots + 'pins.json', JSON.stringify({ ...pins, key_ids: ['x'] }));
  check('but not for a key nobody pinned', agent(['check', ap2.id, '--pins', shots + 'pins.json', ...P], null, 1).ok === false); }
agent(['resolve', ap2.id, '--text', 'Paid at 10:07']);

// ---- From now on ----
const q = { key: 'web/restart', topic: 'server/web', title: 'Restart the website container?', facts: [{ text: 'Memory at 94%', source: 'docker stats' }],
  answer: { type: 'choice', options: [{ id: 'yes', label: 'Yes, restart' }, { id: 'no', label: 'No' }] }, recommendation: { option: 'yes', reason: 'Takes 5 seconds' }, if_unanswered: 'The site may slow down' };
const r = agent(['ask', '-'], q);
await open(r.id, 'Restart the website');
check('what happens without an answer is on the screen', (await page.textContent('article footer')).includes('may slow down'));
await page.click('button:has-text("From now on")');
check('the box starts empty', (await page.inputValue('.standing textarea')) === '');
await page.fill('.standing textarea', 'Always restart it above 90%');
await shot('27-from-now-on');
await page.click(primary);
a = await until(r.id, 'answered');
check('the wish reaches the agent', a.always === 'Always restart it above 90%' && a.response.value.option === 'yes', a);
await open(r.id, 'Restart the website');
check('the wish waits to be taken on', (await page.textContent('.wish')).includes('Waiting for Otto'), await page.textContent('.wish'));
agent(['resolve', r.id, '--text', 'Restarted at 07:14', '--rule-kept', 'Restart without asking above 90% memory']);
await page.waitForSelector('.wish:has-text("says it will follow this")');
await page.waitForTimeout(1500);
await shot('28-rule-kept');
await page.click('.wish button:has-text("Change or end this")');
await page.fill('.sheet textarea', 'Stop restarting it by yourself');
await page.waitForTimeout(300);
await shot('29-end-rule');
await page.click('.sheet [data-sheet-primary]');
await page.waitForSelector('.toast:has-text("Sent to Otto")');
let tasks = agent(['open']).asks.filter((x) => x.kind === 'task');
check('ending a rule is a task with a wish, in the same topic', tasks.length === 1 && tasks[0].always === 'Stop restarting it by yourself' && tasks[0].topic === 'server/web', tasks);
agent(['use', tasks[0].id]);
agent(['resolve', tasks[0].id, '--text', 'Taken out', '--rule-kept', 'Ask before every restart']);
const again = agent(['ask', '-'], { ...q, title: 'Restart it again?' });
check('the next Ask knows the last answer', again.previous && again.previous.always === 'Always restart it above 90%', again.previous);
await open(again.id, 'Restart it again');
check('and reminds the person', (await page.textContent('article')).includes('you said, from now on'));

// ---- It changed under the thumb ----
await page.route('**/client/v1/sync**', (rt) => rt.abort());
// The poll already under way ends with this one; after it the app hears nothing.
agent(['withdraw', agent(['ask', '-'], { key: 'x', topic: 'server/web', kind: 'notice', title: 'Never mind' }).id, '--reason', 'Only a test']);
await page.waitForTimeout(700);
await page.click('button:has-text("Add a note")');
await page.fill('textarea.note:visible', 'After the backup');
agent(['update', again.id, '-'], { title: 'Restart it again, and lose the cache?' });
await page.click(primary);
await page.waitForSelector('.banner:has-text("This changed while you answered")');
check('nothing was sent for a text that changed', !agent(['get', again.id]).response);
check('the new text is on the screen', (await page.textContent('article h1')).includes('lose the cache'));
check('what was typed is still there', (await page.inputValue('textarea.note:visible')) === 'After the backup');
await shot('30-changed');
await page.unroute('**/client/v1/sync**');
await page.click(primary);
a = await until(again.id, 'answered');
check('the second try counts', a.response.revision === 2 && a.response.note === 'After the backup', a.response);
agent(['resolve', again.id, '--text', 'Restarted after the backup']);

// ---- Later ----
const l = agent(['ask', '-'], { key: 'later', topic: 'server/web', title: 'Which logs may go?', answer: { type: 'text' } });
await open(l.id, 'Which logs');
await page.click('.dock button:has-text("Later")');
await page.click('.sheet .menu-row:has-text("In an hour")');
await page.waitForFunction(() => !document.querySelector('.sheet-wrap'));
await list();
await page.waitForSelector('h2:has-text("Later")');
check('put off: out of the count', (await page.getAttribute('html', 'data-open')) === '0');
await shot('31-later');

// ---- A task ----
agent(['tasks', 'server/web', 'on']);
await page.reload();
await page.click('button.add');
await page.fill('.sheet textarea', 'Clean the old logs\nKeep 30 days');
await page.waitForTimeout(300);
await shot('32-new-task');
await page.click('.sheet [data-sheet-primary]');
await page.waitForSelector('.toast:has-text("Sent to Otto")');
tasks = agent(['open']).asks.filter((x) => x.kind === 'task');
check('the task is the agent’s turn', tasks.length === 1 && tasks[0].title === 'Clean the old logs' && tasks[0].state === 'answered' && tasks[0].topic === 'server/web', tasks);
check('with the rest under it', agent(['get', tasks[0].id]).detail === 'Keep 30 days');
await open(tasks[0].id, 'Clean the old logs');
check('it says it was not picked up', (await page.textContent('article')).includes('Not picked up yet'));
await shot('33-task');
agent(['follow-up', tasks[0].id, '-'], { title: 'The archive too?', answer: { type: 'choice', options: [{ id: 'y', label: 'Yes' }, { id: 'n', label: 'No' }] }, recommendation: { option: 'n', reason: 'It is small' } });
await page.waitForSelector('article h1:has-text("The archive too?")');
await page.click(primary);
a = await until(tasks[0].id, 'answered');
agent(['use', tasks[0].id, '--response', a.response.id]);
agent(['resolve', tasks[0].id, '--text', 'Cleaned']);
await list();
await page.click('button.add');
await page.fill('.sheet textarea', 'Not needed');
await page.click('.sheet [data-sheet-primary]');
await page.waitForSelector('.toast:has-text("Sent to Otto")');
tasks = agent(['open']).asks.filter((x) => x.kind === 'task');
await open(tasks[0].id, 'Not needed');
await page.click('button:has-text("Cancel this task")');
await page.waitForSelector('.toast:has-text("Cancelled")');
check('a cancelled task is gone', agent(['get', tasks[0].id]).state === 'withdrawn');

// ---- Not used in time, a sent answer without a server, agents ----
const off = agent(['ask', '-'], { key: 'off', topic: 'server/web', title: 'Keep the staging site?', answer: { type: 'text' } });
await open(off.id, 'Keep the staging');
await page.fill('.answer textarea', 'Until March');
for (let i = 0; i < 40 && agent(['get', off.id]).state !== 'seen'; i++) await page.waitForTimeout(100);
await page.waitForTimeout(700);
check('being marked as seen leaves what was typed', (await page.inputValue('.answer textarea')) === 'Until March');
await page.route('**/client/v1/**', (rt) => rt.abort());
await page.click(primary);
await page.waitForSelector('.celebrate-title:has-text("Not sent yet")');
await page.unroute('**/client/v1/**');
await page.reload();
a = await until(off.id, 'answered');
check('an answer kept on the phone goes out later', a.response.value.text === 'Until March', a.response);

await page.goto(APP + '#/settings/agents');
await page.click('button.cell.row:has-text("Otto (servers)")');
await page.waitForSelector('.sheet input.switch');
await page.waitForTimeout(300);
await shot('34-agent');
const saved = page.waitForResponse((x) => x.url().includes('/agents/') && x.request().method() === 'PATCH');
await page.click('.sheet input[aria-label="Can interrupt"]');
check('may interrupt is the person’s to say', (await saved).ok());
await page.goto(APP + '#/settings/notifications');
await page.waitForSelector('form.delivery');
await shot('35-notifications');
await browser.close();
console.log(failed ? failed + ' failed' : 'all passed');
process.exit(failed ? 1 : 0);
