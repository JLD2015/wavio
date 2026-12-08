// End-to-end smoke test against a real Wavio server: sends two TEST Asks (mode
// "test", so no answer can ever authorize a live action) and waits for the
// person's answers.
//
//   WAVIO_URL=https://inbox.example.com AGENT=test.agent@fernhill.example \
//   PRINCIPAL=sam@fernhill.example AGENT_TOKEN=hag_… node tools/wavio-smoke.mjs
import { createHash } from 'node:crypto';
import { canonical, ulid } from '../deploy/pwa/js/enc.js';

const BASE = (process.env.WAVIO_URL || 'https://inbox.example.com') + '/agent/v1';
const { AGENT, PRINCIPAL, AGENT_TOKEN: TOKEN } = process.env;
const WAIT_MIN = Number(process.env.WAIT_MIN || 15);
if (!AGENT || !PRINCIPAL || !TOKEN) { console.error('set AGENT, PRINCIPAL and AGENT_TOKEN'); process.exit(2); }
const H = { Authorization: 'Bearer ' + TOKEN, 'HILP-Version': '2027-01', 'Content-Type': 'application/json' };

async function call(method, path, body) {
  const r = await fetch(BASE + path, { method, headers: H, body: body && JSON.stringify(body) });
  const t = await r.text();
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${t}`);
  return t ? JSON.parse(t) : null;
}

async function put(a) {
  const id = ulid();
  const ask = { hilp: '2027-01', id, agent: AGENT, principal: PRINCIPAL, mode: 'test', urgency: 'normal',
    expires: new Date(Date.now() + 2 * 3600e3).toISOString(), ...a };
  if (ask.action) ask.action.digest = 'sha-256=' + createHash('sha256').update(canonical({ mode: ask.mode, params: ask.action.params, type: ask.action.type })).digest('base64url');
  const res = await call('PUT', '/asks/' + id, ask);
  console.log(`sent ${a.kind}: ${id} (${res.state})`);
  return id;
}

const q = await put({ topic: 'test/smoke', kind: 'question', title: 'TEST: Does this notification reach your phone?',
  detail: 'A test from Claude. Nothing happens whatever you answer.',
  recommendation: { option: 'yes', reason: 'Tap it if the notification arrived' },
  answer: { type: 'choice', options: [{ id: 'yes', label: 'Yes, it arrived' }, { id: 'no', label: 'No, I opened the app' }] } });
const a = await put({ topic: 'test/smoke', kind: 'approval', title: 'TEST: Approve this pretend payment with Face ID',
  detail: 'A test approval. There is no real payment or action behind it.',
  facts: [{ text: 'Pretend payment of R 1.00 to "Test supplier"', source: 'smoke test' }],
  recommendation: { option: 'approve', reason: 'Checks that Face ID signs approvals' },
  answer: { type: 'choice', options: [{ id: 'approve', label: 'Approve' }, { id: 'decline', label: 'Decline' }] },
  action: { type: 'test.noop', params: { amount: '1.00 ZAR', payee: 'Test supplier' } }, assurance: 'A2' });

const pending = new Map([[q, 'question'], [a, 'approval']]);
const until = Date.now() + WAIT_MIN * 60e3;
while (pending.size && Date.now() < until) {
  for (const [id, kind] of pending) {
    const s = await call('GET', '/asks/' + id);
    const r = s.responses?.[0];
    if (r) {
      console.log(`${kind} answered: ${JSON.stringify(r.value)} assurance ${r.assurance || '-'} proof ${r.proof?.type || '-'} at ${r.at || r.created || ''}`);
      await call('POST', `/asks/${id}/events`, { id: ulid(), type: 'resolve', response: r.id, text: 'Test received. Thank you.' }).catch((e) => console.log('resolve:', e.message));
      pending.delete(id);
    }
  }
  if (pending.size) await new Promise((r) => setTimeout(r, 5000));
}
for (const [id, kind] of pending) console.log(`${kind} ${id}: no answer within ${WAIT_MIN} minutes`);
process.exit(pending.size ? 1 : 0);
