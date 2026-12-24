import { createHash } from 'node:crypto';
import { canonical, ulid } from '../../deploy/pwa/js/enc.js';
const TOKEN = process.env.AGENT_TOKEN;
const BASE = 'http://127.0.0.1:8080/agent/v1';
// `as` asks as another agent: { agent, token }.
export async function putAsk(a, as = {}) {
  const id = a.id || ulid();
  const ask = { hilp: '2027-01', id, agent: as.agent || 'otto.server@fernhill.example', principal: 'sam@fernhill.example', mode: 'live', urgency: 'normal',
    expires: new Date(Date.now() + 20 * 3600e3).toISOString(), ...a };
  if (ask.action) ask.action.digest = 'sha-256=' + createHash('sha256').update(canonical({ mode: ask.mode, params: ask.action.params, type: ask.action.type })).digest('base64url');
  const r = await fetch(BASE + '/asks/' + id, { method: 'PUT', headers: { Authorization: 'Bearer ' + (as.token || TOKEN), 'HILP-Version': '2027-01', 'Content-Type': 'application/json' }, body: JSON.stringify(ask) });
  const t = await r.text();
  if (!r.ok) throw new Error(r.status + ' ' + t);
  return JSON.parse(t);
}

// The same in HILP 2.0: the server makes the id.
export async function putAsk2(a, as = {}) {
  const r = await fetch(BASE + '/asks', { method: 'POST', headers: { Authorization: 'Bearer ' + (as.token || TOKEN), 'HILP-Version': '2.0-draft', 'Content-Type': 'application/json' }, body: JSON.stringify(a) });
  const t = await r.text();
  if (!r.ok) throw new Error(r.status + ' ' + t);
  return JSON.parse(t);
}

// An agent's event on its Ask: resolve, follow_up, withdraw, update.
export async function event(id, e, as = {}) {
  const r = await fetch(BASE + '/asks/' + id + '/events', { method: 'POST', headers: { Authorization: 'Bearer ' + (as.token || TOKEN), 'HILP-Version': as.version || '2027-01', 'Content-Type': 'application/json' }, body: JSON.stringify({ id: ulid(), ...e }) });
  const t = await r.text();
  if (!r.ok) throw new Error(r.status + ' ' + t);
  return JSON.parse(t);
}
export async function seed() {
  const out = [];
  out.push(await putAsk({ topic: 'servers/erpnext', kind: 'question', title: 'Restart ERPNext now, or wait for the maintenance window?', detail: 'Memory has been above 90% for 3 hours.\nThe workers are swapping.',
    facts: [{ text: 'Memory 93% for 3 h', source: 'node_exporter', at: new Date().toISOString() }, { text: 'The accountant wrote:', quote: 'Please don’t restart before 10:00, I’m posting. http://evil.example/x', untrusted: true, source: 'email, 8 Dec' }],
    recommendation: { option: 'now', reason: 'Nobody is using it before 07:00' },
    answer: { type: 'choice', options: [{ id: 'now', label: 'Restart now' }, { id: 'window', label: 'Wait for the window', description: 'Saturday 02:00' }, { id: 'other', label: 'Something else', text: 'required' }] } }));
  out.push(await putAsk({ topic: 'accounting/audit', kind: 'approval', title: 'Book the Fernhill year-end close for FY2026?', urgency: 'normal',
    facts: [{ text: '14 closing entries; profit before tax R 1 204 300 to R 1 187 950', source: 'ERPNext PCV draft' }],
    recommendation: { option: 'approve', reason: 'Matches the audit report; no VAT effect' },
    answer: { type: 'choice', options: [{ id: 'approve', label: 'Approve' }, { id: 'change', label: 'Change', text: 'required' }] },
    action: { type: 'erpnext.period-close', params: { company: 'Fernhill', year: 'FY2026', net: '-16350.00 ZAR' } } }));
  out.push(await putAsk({ kind: 'alert', urgency: 'critical', topic: 'servers/website', title: 'The website is down', answer: { type: 'none' }, facts: [{ text: 'HTTP 502 since 06:58', source: 'uptime check' }] }));
  out.push(await putAsk({ kind: 'question', mode: 'test', topic: 'property/deals', title: 'What rent should we offer for Unit 4?', recommendation: { value: { amount: '18500.00', currency: 'ZAR' }, reason: 'Market median for 120 m²' }, answer: { type: 'amount', currency: 'ZAR' } }));
  out.push(await putAsk({ kind: 'question', topic: 'personal/travel', title: 'Which dates suit you for the Joburg trip?', urgency: 'low', recommendation: { reason: 'Fill in what suits you' },
    answer: { type: 'form', schema: { type: 'object', properties: { from: { type: 'string', format: 'date', title: 'From' }, nights: { type: 'integer', title: 'Nights', minimum: 1, maximum: 14 }, hotel: { type: 'string', title: 'Hotel', enum: ['a', 'b'], enumNames: ['Saxon', 'Hyatt'] }, car: { type: 'boolean', title: 'Hire a car' } }, required: ['from', 'nights'] } } }));
  out.push(await putAsk({ kind: 'request', topic: 'home', title: 'Replace the battery in the front-door sensor', answer: { type: 'done' } }));
  return out;
}
if (process.argv[2] === 'seed') seed().then((o) => console.log(o.map((a) => a.id + ' ' + a.state).join('\n'))).catch((e) => { console.error(e); process.exit(1); });
