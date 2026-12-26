// One Ask: the card in the list, and the full view with its answer.
import { h, relative, when, toast, busy, sheet, toggle, ago, haptic, unbroken } from './ui.js';
import { icon, seal, voice } from './icons.js';
import { ulid, nowUTCSeconds } from './enc.js';
import { kv } from './db.js';
import { call } from './api.js';
import { b64url, utf8 } from './enc.js';
import { enqueue, isOpen, isLater, syncOnce } from './sync.js';
import * as passkey from './passkey.js';
import { taskSheet, takesRules } from './task.js';

// What the agent is doing, as the second half of a sentence that starts with its name.
const SAYS = { question: 'asks', approval: 'needs your approval', request: 'asks you to do this', notice: 'lets you know', alert: 'raised an alert', task: 'has your task' };
const URGENCY_RANK = { critical: 0, normal: 1, low: 2 };
const KNOWN_TYPES = new Set(['confirm', 'choice', 'multi', 'text', 'number', 'amount', 'date', 'form', 'none', 'done']);
const ANSWERABLE_KINDS = ['question', 'approval', 'request'];
// The person's own answer, {text} alone, in place of the offered ones: a
// "Something else" row on a choice, a switch on these other types.
const OWN = ':own';
// A request ('done') has no switch: its one box is the person's own answer,
// and the button follows what is in it.
const OWN_SWITCH = new Set(['confirm', 'multi', 'number', 'amount', 'date', 'form']);

// An Ask keeps the version of HILP it was made under. An approval from before
// 2.0 is shown, signed and sent the way it was asked; for any other old Ask the
// server turns a 2.0 answer into the form its agent reads.
const OLD = '2027-01';
const isOld = (ask) => ask.made_under === OLD;
const oldApproval = (ask) => isOld(ask) && ask.kind === 'approval';
const approval = (ask) => !isOld(ask) && ask.kind === 'approval';
const signs = (ask) => approval(ask) || ask.assurance === 'A2';
const last = (ask) => (ask.responses || []).at(-1);
const closed = (ask) => ['resolved', 'expired', 'withdrawn'].includes(ask.state);
// A yes or no the agent hasn't used yet can still be changed.
const changeable = (ask) => approval(ask) && ask.state === 'answered' && !ask.used && new Date(ask.expires) > new Date();
const cap = (t) => t.charAt(0).toUpperCase() + t.slice(1);

// What the passkey prompt will ask for on this device, for button labels.
// iPhones with a home button are shorter than 812 points and use Touch ID.
const AUTH = /iPhone/.test(navigator.userAgent) && Math.max(screen.width, screen.height) >= 812 ? 'Face ID' : 'passkey';
const authIcon = () => icon(AUTH === 'Face ID' ? 'faceid' : 'key');

export function sortAsks(list) {
  return list.slice().sort((a, b) =>
    (URGENCY_RANK[a.urgency] ?? 1) - (URGENCY_RANK[b.urgency] ?? 1) ||
    (a.expires ? new Date(a.expires) : 8e15) - (b.expires ? new Date(b.expires) : 8e15) ||
    new Date(b.created) - new Date(a.created));
}

const kindOf = (ask) => (SAYS[ask.kind] ? ask.kind : 'notice');
const agentInfo = (ask) => ask.agent_info || { name: ask.agent, id: ask.agent, operator: (ask.agent || '').split('@')[1] };
export const agentName = (ask) => { const i = agentInfo(ask); return i.name || i.id || 'The agent'; };
// "Otto (servers)" is "Otto" in a sentence.
export const shortName = (ask) => agentName(ask).replace(/\s*\(.*\)\s*$/, '') || agentName(ask);

export const face = (ask) => h('span', { class: 'face' }, voice(agentInfo(ask).id || agentName(ask)));

function stateLine(ask) {
  switch (ask.state) {
    case 'answered':
      if (ask.used) return shortName(ask) + ' is on it';
      return ask.kind === 'task' && !last(ask) ? 'Not picked up yet' : 'Answered, waiting for ' + shortName(ask);
    case 'input_required': return shortName(ask) + (approval(ask) ? ' came back to you' : ' asked something more');
    case 'resolved': return 'Done' + (ask.resolution && ask.resolution.result === 'not_done' ? ' (not done)' : ask.resolution && ask.resolution.result === 'partly_done' ? ' (partly done)' : '');
    case 'expired': return unused(ask) ? 'Approved, but ' + shortName(ask) + ' did not use it in time' : 'Expired';
    case 'withdrawn': return ask.kind === 'task' ? 'Cancelled' : 'Withdrawn by ' + shortName(ask);
    default: return null;
  }
}

const unused = (ask) => approval(ask) && ask.state === 'expired' && last(ask) && last(ask).outcome === 'approved';

// The countdown appears when the end is near: within two days on the Ask
// itself, within half a day on its card in the list.
function expiryNote(ask, within = 48) {
  if (!ask.expires || !isOpen(ask)) return null;
  const ms = new Date(ask.expires) - Date.now();
  if (ms > within * 3600e3) return null;
  return h('span', { class: 'expires' + (ms < 3 * 3600e3 ? ' soon' : '') }, 'Expires ' + relative(ask.expires));
}

function optionLabel(spec, id) {
  const o = (spec.options || []).find((x) => x.id === id);
  return o ? o.label : id;
}

// The recommendation as a ready answer, if one tap can give it.
function recommendedValue(spec, rec) {
  if (!rec || !spec) return null;
  if (rec.option) {
    const o = (spec.options || []).find((x) => x.id === rec.option);
    if (!o || o.text === 'required') return null;
    if (spec.type === 'choice') return { option: rec.option };
    if (spec.type === 'multi') return { options: [rec.option] };
    return null;
  }
  if (rec.value === undefined || rec.value === null) return null;
  const v = rec.value;
  if (typeof v === 'object' && !Array.isArray(v)) return v;
  switch (spec.type) {
    case 'confirm': return typeof v === 'boolean' ? { confirm: v } : null;
    case 'text': return { text: String(v) };
    case 'number': return typeof v === 'number' ? { number: v } : null;
    case 'date': return { date: String(v) };
    case 'amount': return { amount: String(v), currency: spec.currency };
    default: return null;
  }
}

// The answer in words, with its note (value.text) after it.
function describeValue(spec, v, note) {
  if (note) return [describeValue(spec, v), note].filter(Boolean).join(': ');
  if (!v) return '';
  const head = describeMain(spec, v);
  if (head === null) return v.text || JSON.stringify(v);
  return head + (v.text ? ': ' + v.text : '');
}

// An amount as the phone writes money ("R 18 500,00" in South Africa), never
// rounding away a decimal the agent gave. Only the display changes.
function money({ amount, currency }) {
  const places = (String(amount).split('.')[1] || '').length;
  try {
    // At least the currency's own decimals, and never fewer than the agent gave
    // (1000.5 JPY is ¥1,000.5, not ¥1,001).
    const std = new Intl.NumberFormat(undefined, { style: 'currency', currency }).resolvedOptions().maximumFractionDigits;
    return new Intl.NumberFormat(undefined, { style: 'currency', currency, maximumFractionDigits: Math.max(places, std) }).format(Number(amount));
  } catch {
    return currency + ' ' + amount;
  }
}

// What was typed as an amount, as the protocol's plain number, or null. The
// phone's keypad types the region's own decimal mark ("18500,50" in South
// Africa), so either mark counts. Three digits after it are thousands
// ("1,250"), unless the currency has three decimals.
const MARK = new Intl.NumberFormat().formatToParts(0.5).find((p) => p.type === 'decimal').value;
function plainAmount(typed, currency) {
  const t = typed.replace(/[\s'’]/g, '');
  let decimals = 2;
  try { decimals = new Intl.NumberFormat('en', { style: 'currency', currency }).resolvedOptions().maximumFractionDigits; } catch { /* not a currency code */ }
  const thousands = /^[1-9]\d{0,2}(,\d{3})+$|^[1-9]\d{0,2}(\.\d{3})+$/.test(t) && (decimals < 3 || t.split(/[.,]/).length > 2);
  const [, whole, end] = thousands ? [, t, ''] : /^(.*?)(?:[.,](\d*))?$/.exec(t);
  if (!/^\d+$|^\d{1,3}(,\d{3})+$|^\d{1,3}(\.\d{3})+$/.test(whole) || (end || '').length > 4) return null;
  return whole.replace(/[.,]/g, '') + (end ? '.' + end : '');
}

// "2027-02-01" as the phone writes a date ("01 Feb 2027").
function day(iso) {
  const d = new Date(iso + 'T00:00');
  return isNaN(d) ? String(iso) : d.toLocaleDateString(undefined, { dateStyle: 'medium' });
}

// One field of a form in the words the form used ("Hotel: Saxon").
function fieldInWords(p, name, x) {
  const said = typeof x === 'boolean' ? (x ? 'Yes' : 'No')
    : p.enum && p.enumNames ? p.enumNames[p.enum.indexOf(x)] ?? x
      : p.format === 'date' ? day(x) : p.format === 'date-time' ? when(x) : x;
  return (p.title || name) + ': ' + said;
}

function describeMain(spec, v) {
  if (v.option) return optionLabel(spec, v.option);
  if (v.options) return v.options.map((o) => optionLabel(spec, o)).join(', ') || 'None';
  if ('confirm' in v) return v.confirm ? 'Yes' : 'No';
  if (v.amount) return money(v);
  if ('number' in v) return String(v.number);
  if (v.date) return day(v.date);
  if (v.done) return 'Done';
  if (v.fields) return Object.entries(v.fields).map(([k, x]) => fieldInWords(((spec.schema || {}).properties || {})[k] || {}, k, x)).join(', ');
  if (v.until) return 'Until ' + when(v.until);
  return null;
}

function recommendationLabel(spec, rec) {
  if (!rec) return '';
  if (rec.outcome) return rec.outcome === 'approved' ? 'Approve' : 'Decline';
  if (rec.option) return optionLabel(spec, rec.option);
  return describeValue(spec, recommendedValue(spec, rec));
}

// ---- The card in a list ----

// The answer a response replies to: the Ask's own, or its follow-up's.
const specOf = (ask, r) => (r.follow_up && ask.follow_up && ask.follow_up.id === r.follow_up && ask.follow_up.answer) || ask.answer || {};

// What you said, for a row under Done.
function yourAnswer(ask) {
  const r = (ask.responses || []).at(-1);
  if (!r) return '';
  if (r.outcome === 'approved') return 'You approved';
  if (r.outcome === 'declined') return 'You declined';
  if (r.outcome === 'other') return 'You: ' + r.note;
  if (r.outcome !== 'answered') return '';
  return 'You: ' + (describeValue(specOf(ask, r), r.value, r.note) || 'Got it');
}

// A row: whose it is, what it asks, and one line that reads as a sentence
// ("Otto (servers) suggests Restart now"). `hero` is the first in line: the
// same Ask, large, on ink.
export function card(ask, pending, { hero = false, on = false } = {}) {
  const cur = ask.state === 'input_required' && ask.follow_up && ask.follow_up.title ? ask.follow_up : ask;
  const open = isOpen(ask) && !pending;
  const later = open && isLater(ask);
  const rec = open ? recommendationLabel(cur.answer || ask.answer || {}, cur.recommendation) : '';
  const critical = open && ask.urgency === 'critical';
  const who = h('span', { class: 'who' }, agentName(ask));
  const test = ask.mode === 'test' ? h('span', { class: 'tag test' }, 'TEST') : null;
  const line = pending ? [h('span', { class: 'pending' + (pending === 'Not sent' ? ' failed' : '') }, pending)]
    : later ? [who, ' · back ' + relative(ask.deferred_until)]
    : !open ? [['expired', 'withdrawn'].includes(ask.state) || (ask.kind === 'task' && !ask.resolution) ? stateLine(ask) : [yourAnswer(ask), ask.resolution && ask.resolution.text].filter(Boolean).join(' · ') || stateLine(ask)]
      : [critical && !hero ? h('span', { class: 'urgent' }, 'Urgent · ') : null, hero ? null : who,
        ask.state === 'input_required' ? (approval(ask) ? (hero ? 'Came back to you' : ' came back to you') : hero ? 'Asked something more' : ' asked something more')
          : rec ? [hero ? 'Suggests ' : ' suggests ', h('b', null, rec)]
            : hero ? ask.topic || '' : ask.topic ? ' · ' + ask.topic : ''];
  const key = open && signs(ask) ? h('span', { class: 'needs-key', role: 'img', 'aria-label': 'Signed with ' + (AUTH === 'passkey' ? 'your passkey' : AUTH) }, authIcon()) : null;
  const age = h('span', { class: 'ago' }, ago(ask.updated || ask.created));
  const title = h('div', { class: 'card-title' }, unbroken(cur.title));
  const foot = h('div', { class: 'card-foot' }, test, h('span', { class: 'sum' }, line));
  return h('a', {
    class: 'card' + (hero ? ' hero' : '') + (critical ? ' critical' : '') + (open ? '' : ' quiet') + (on ? ' on' : ''),
    href: '#/ask/' + encodeURIComponent(ask.id),
    'aria-current': on ? 'true' : null,
    dataset: { ask: ask.id, state: pending ? 'pending' : ask.state },
  }, hero ? [
    h('div', { class: 'hero-top' }, face(ask), who, critical ? h('span', { class: 'tag' }, 'Urgent') : null, age),
    title,
    h('div', { class: 'hero-foot' }, h('div', null, foot, expiryNote(ask, 12)), key, h('span', { class: 'go', 'aria-hidden': 'true' }, icon('arrow'))),
  ] : [
    face(ask),
    h('div', { class: 'card-main' }, title, foot, open ? expiryNote(ask, 12) : null),
    h('div', { class: 'card-side' }, age, key),
  ]);
}

// ---- The full view ----

function facts(list) {
  if (!list || !list.length) return null;
  return h('ul', { class: 'facts' }, list.map((f) => h('li', null,
    f.sensitive ? h('div', { class: 'private' }, icon('lock'), 'Private') : null,
    h('div', { class: 'fact-text' }, f.text),
    f.quote ? h('blockquote', { class: f.untrusted ? 'untrusted' : '' },
      f.untrusted ? h('div', { class: 'quote-label' }, 'Their words, not ' + 'the agent’s') : null,
      h('div', { class: 'quote-text' }, f.quote)) : null,
    (f.source || f.at) ? h('div', { class: 'source' }, [f.source, f.at ? when(f.at) : null].filter(Boolean).join(' · ')) : null)));
}

// The approval's parameters, one row per value, exactly as signed: a key that
// isn't plain is quoted, so {"payee.iban": x} and {"payee": {"iban": y}}
// never look alike; an empty object still shows; strings keep their case and
// show control and format characters (bidi overrides, zero-width) as code points.
function flatten(obj, prefix = '', out = []) {
  for (const [k, v] of Object.entries(obj || {})) {
    const seg = /^[A-Za-z0-9_-]+$/.test(k) ? k : JSON.stringify(visible(k));
    const key = prefix ? prefix + '.' + seg : seg;
    if (v && typeof v === 'object' && !Array.isArray(v) && Object.keys(v).length) flatten(v, key, out);
    else out.push([key, visible(typeof v === 'string' ? v : JSON.stringify(v))]);
  }
  return out;
}
const visible = (s) => s.replace(/[\p{Cc}\p{Cf}]/gu, (c) => '⟨U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0') + '⟩');

// "erpnext.period-close" reads as "Period close" in "erpnext".
function humanType(t) {
  const parts = visible(String(t)).split('.');
  const verb = parts.pop().replace(/[-_]/g, ' ');
  return { verb: verb.charAt(0).toUpperCase() + verb.slice(1), system: parts.join('.') };
}

// What the signature covers: every param, exactly as the agent sent it.
function actionBlock(ask) {
  if (!ask.action) return null;
  const t = humanType(ask.action.type);
  return h('section', { class: 'action' },
    h('div', { class: 'action-head' },
      h('h3', null, 'You are approving'),
      h('div', { class: 'action-type' }, t.verb),
      t.system ? h('div', { class: 'action-system' }, 'in ', t.system) : null),
    // The marks at both ends of a row tell when all of it was on the screen.
    h('table', null, flatten(ask.action.params).map(([k, v]) => h('tr', null, h('th', { scope: 'row' }, h('i', { class: 'mark' }), k), h('td', null, v, h('i', { class: 'mark' }))))),
    h('div', { class: 'digest', title: ask.action.digest }, icon('lock'),
      !isOld(ask) ? h('span', null, 'You sign this, and the text you see here') : h('span', null, ask.assurance === 'A2' ? 'You sign exactly this · ' : 'Bound to exactly this · ', h('code', null, String(ask.action.digest).replace(/^sha-256=/, '').slice(0, 10) + '…'))));
}

function responsesBlock(ask, ctx) {
  const list = ask.responses || [];
  if (!list.length && !ask.resolution && !ask.withdrawal) return null;
  const verb = { approved: 'You approved', answered: 'You answered', declined: 'You declined', deferred: 'You put it off', question: 'You asked back',
    other: ask.kind === 'approval' ? 'You asked for a change' : 'You answered' };
  const glyph = { approved: 'check', answered: 'check', declined: 'x', deferred: 'moon', question: 'reply', other: 'reply' };
  const said = (r) => describeValue(specOf(ask, r), r.value || (r.until ? { until: r.until } : null), r.note);
  return h('section', { class: 'timeline' },
    h('h3', { class: 'label' }, 'What happened'),
    list.map((r) => h('div', { class: 'event e-' + r.outcome },
      h('span', { class: 'event-dot' }, icon(glyph[r.outcome] || 'check')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, verb[r.outcome] || r.outcome),
        said(r) ? h('div', { class: 'event-value' }, said(r)) : null,
        r.standing_rule ? h('div', { class: 'rule' }, icon('rule'), h('span', null, 'From now on: ' + r.standing_rule.text)) : null,
        h('div', { class: 'source' }, [when(r.at), r.device_name || (ctx.deviceNames && ctx.deviceNames[r.device])].filter(Boolean).join(' · '),
          r.assurance === 'A2' || r.signed ? h('span', { class: 'signed' }, icon('lock'), 'Signed with a passkey') : null)))),
    ask.resolution ? h('div', { class: 'event e-resolution r-' + ask.resolution.result },
      h('span', { class: 'event-dot' }, icon(ask.resolution.result === 'not_done' ? 'x' : 'check')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, 'What ' + shortName(ask) + ' did'),
        h('div', { class: 'event-value' }, ask.resolution.text || ask.resolution.result))) : null,
    ask.withdrawal ? h('div', { class: 'event e-withdrawn' },
      h('span', { class: 'event-dot' }, icon('x')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, stateLine(ask)),
        ask.withdrawal.reason ? h('div', { class: 'event-value' }, ask.withdrawal.reason) : null)) : null);
}

function recommendationCard(ask, cur, spec) {
  const rec = cur.recommendation;
  if (!rec) return null;
  const label = recommendationLabel(spec, rec);
  return h('section', { class: 'rec' },
    h('p', { class: 'rec-line' }, shortName(ask) + (label ? ' suggests ' : '’s advice'), label ? h('strong', { class: 'rec-value' }, label) : null),
    rec.reason ? h('p', { class: 'reason' }, rec.reason) : null);
}

// What became of something the person wants to hold from now on. The agent
// keeps it, not the app, so this shows both sides' words.
function wishBlock(ask) {
  const rule = ask.resolution && ask.resolution.rule;
  const words = ask.always || (rule && rule.wish) || (ask.state === 'expired' && (ask.responses || []).map((r) => r.always).filter(Boolean).at(-1));
  if (!words) return null;
  const name = shortName(ask);
  const lost = (rule && !rule.kept) || ask.state === 'expired';
  const change = !lost && takesRules(ask.agent) ? h('button', { type: 'button', class: 'link', onclick: () => taskSheet({ agent: ask.agent, topic: ask.topic, always: true }) }, 'Change or end this') : null;
  return h('section', { class: 'wish' + (lost ? ' lost' : '') },
    h('h3', { class: 'label' }, lost ? name + ' did not take this on' : rule ? name + ' says it will follow this' : 'Waiting for ' + name + ' to take this on'),
    h('p', null, h('span', { class: 'desc' }, 'You said, from now on'), words),
    rule ? h('p', null, h('span', { class: 'desc' }, lost ? 'Why' : 'What it keeps'), rule.text) : null,
    change);
}

// The last Ask about the same matter ended with a lasting answer, and yet the
// agent asks again: the person should know what they said.
function saidBefore(ask) {
  const p = ask.previous;
  if (!p || !p.always || !isOpen(ask)) return null;
  return h('div', { class: 'also' }, 'On ' + new Date(p.at).toLocaleDateString(undefined, { day: 'numeric', month: 'long' }) + ' you said, from now on: “' + p.always + '”');
}

// The answer that didn't count because the Ask changed under it.
const PARTS = { title: 'the question', detail: 'the details', facts: 'what it knows', recommendation: 'the suggestion', answer: 'the answers', expires: 'when it expires', if_unanswered: 'what happens without an answer', follow_up: 'what was added' };
const snapshot = (ask) => Object.fromEntries(Object.keys(PARTS).map((k) => [k, JSON.stringify(ask[k] ?? null)]));
function changedNote(ask, draft) {
  if (!draft) return null;
  const now = snapshot(ask);
  const what = Object.keys(PARTS).filter((k) => draft.seen && draft.seen[k] !== now[k]).map((k) => PARTS[k]);
  if (draft.live) {
    // Still being written: it is in its boxes below, and nothing was refused.
    return what.length ? h('div', { class: 'banner warn' }, icon('alert'), h('div', null, h('strong', null, 'This changed while you were answering'),
      h('span', null, cap(what.join(', ').replace(/, ([^,]*)$/, ' and $1')) + ' changed. What you wrote is still here.'))) : null;
  }
  const words = [draft.r.note, draft.r.value && draft.r.value.text].filter(Boolean).join(' ');
  return h('div', { class: 'banner warn' }, icon('alert'), h('div', null, h('strong', null, 'This changed while you answered, so nothing was sent'),
    what.length ? h('span', null, cap(what.join(', ').replace(/, ([^,]*)$/, ' and $1')) + ' changed. ') : null,
    h('span', null, words ? 'You had written: “' + words + '”. Read it again, then answer.' : 'Read it again, then answer.')));
}

// Returns the scrolling body and the dock of actions pinned under it.
export function view(ask, ctx) {
  const fu = ask.state === 'input_required' && ask.follow_up && !approval(ask) ? ask.follow_up : null;
  const added = approval(ask) && ask.follow_up;
  const cur = fu || ask;
  const spec = cur.answer || ask.answer || { type: 'none' };
  const answerable = (isOpen(ask) || (ctx.changing && changeable(ask))) && !ctx.pending;
  const st = stateLine(ask);
  const i = agentInfo(ask);
  const k = kindOf(ask);
  const form = !answerable ? null : approval(ask) ? approvalForm(ask, ctx) : answerForm(ask, cur, spec, ctx);

  const body = h('article', { class: 'ask' + (ask.urgency === 'critical' && answerable ? ' critical' : '') + (ask.mode === 'test' ? ' is-test' : '') },
    ask.mode === 'test' ? h('div', { class: 'test-banner' }, h('strong', null, 'TEST'), ' An answer here can never authorize a live action.') : null,
    h('header', { class: 'ask-head' }, face(ask),
      h('div', { class: 'ask-from' },
        h('div', { class: 'says' }, h('strong', { class: 'agent-name' }, i.name || i.id), ' ' + (fu ? 'asks something more' : added && ask.state === 'input_required' ? 'came back to you' : SAYS[k])),
        h('div', { class: 'agent-sub' },
          h('span', { class: 'verified', title: 'Your server authenticated this agent' }, seal(), i.operator || 'verified'),
          ask.topic ? h('span', { class: 'topic' }, ask.topic) : null))),
    ask.also_for && ask.also_for.length ? h('div', { class: 'also' }, 'Also asked by ', ask.also_for.map((a) => a.name || a.id).join(', '), '. One answer goes to all.') : null,
    changedNote(ask, ctx.draft),
    saidBefore(ask),
    fu ? h('details', { class: 'original' }, h('summary', null, h('span', null, 'Original: ' + ask.title), icon('down')), facts(ask.facts)) : null,
    h('h1', null, unbroken(cur.title)),
    isLater(ask) && answerable ? h('div', { class: 'meta' }, h('span', { class: 'state' }, 'Put off. Back ' + relative(ask.deferred_until))) : null,
    h('div', { class: 'meta' },
      ask.urgency === 'critical' ? h('span', { class: 'tag critical' }, 'Urgent') : null,
      ask.urgency === 'low' ? h('span', null, 'When you have time') : null,
      ctx.pending ? h('span', { class: 'pending' + (ctx.pending === 'Not sent' ? ' failed' : '') }, ctx.pending) : st && !isOpen(ask) ? h('span', { class: 'state s-' + ask.state }, st) : null,
      expiryNote(ask)),
    wishBlock(ask),
    added ? h('section', { class: 'context' }, h('h3', { class: 'label' }, 'What ' + shortName(ask) + ' added'), added.detail ? h('p', { class: 'added' }, added.detail) : null, facts(added.facts)) : null,
    // An approval shows what it authorizes before any button that signs it:
    // the passkey sheet can't show the action.
    actionBlock(ask),
    recommendationCard(ask, cur, spec),
    cur.facts && cur.facts.length ? h('section', { class: 'context' }, h('h3', { class: 'label' }, 'What ' + shortName(ask) + ' knows'), facts(cur.facts)) : null,
    cur.detail ? h('details', { class: 'detail', open: ask.kind === 'task' }, h('summary', null, h('span', null, 'Details'), icon('down')), h('pre', null, cur.detail)) : null,
    form ? form.el : null,
    responsesBlock(ask, ctx),
    h('footer', null, 'Asked ', when(ask.created), ask.expires ? [h('br'), 'Expires ', when(ask.expires)] : null,
      isOpen(ask) && !isOld(ask) && (approval(ask) || ['question', 'request'].includes(ask.kind)) ? [h('br'), silence(ask)] : null));

  const dock = form ? form.dock : ctx.pending ? null : changeable(ask) ? changeDock(ask, ctx) : ask.kind === 'task' && ask.state === 'answered' && !ask.used ? cancelDock(ask) : null;
  if (form && form.watch) form.watch(body);
  // What they have typed and chosen so far, in the form of an answer.
  const typed = () => {
    const r = form && form.typed();
    return r ? { r, seen: snapshot(ask), live: true } : null;
  };
  return { body, dock, typed };
}

const silence = (ask) => (ask.if_unanswered ? 'If you don’t answer: ' + ask.if_unanswered : 'If you don’t answer, ' + shortName(ask) + ' does nothing');

const slimDock = (...kids) => h('div', { class: 'dock' }, h('div', { class: 'dock-inner' }, h('div', { class: 'dock-secondary' }, ...kids)));

function changeDock(ask, ctx) {
  return slimDock(h('button', { type: 'button', class: 'quiet', onclick: () => ctx.onChange() }, 'Change my answer'));
}

function cancelDock(ask) {
  return slimDock(h('button', { type: 'button', class: 'quiet', onclick: (e) => busy(e.currentTarget, call('DELETE', '/tasks/' + encodeURIComponent(ask.id)).then(() => syncOnce(0)).then(() => toast('Cancelled.')).catch((err) => { toast(err.message, 'error'); syncOnce(0).catch(() => {}); })) }, 'Cancel this task'));
}

// ---- Approving ----

// The app draws the button, so its words never come from the agent. It works
// only once every line of the action has been on the screen. Words withhold the
// yes: as soon as there is a change to ask for, the button sends that instead.
function approvalForm(ask, ctx) {
  const again = ask.state === 'answered' && last(ask);
  const approved = again && again.outcome === 'approved';
  const draft = ctx.draft && ctx.draft.r.outcome === 'other' ? ctx.draft.r.note : '';
  const ta = h('textarea', { rows: 3, maxlength: 4000, placeholder: 'What should be different?', 'aria-label': 'What should be different', hidden: !draft });
  ta.value = draft;
  const nothing = h('p', { class: 'desc nothing', hidden: true }, 'Nothing is approved yet. ' + shortName(ask) + ' comes back with a new one to approve.');
  const open = h('button', { type: 'button', class: 'extra', hidden: !!draft, onclick: () => { haptic(); open.hidden = true; ta.hidden = false; ta.focus({ preventScroll: true }); } }, icon('plus'), h('span', null, 'Ask for a change'));
  let unread = [];
  const label = h('span', { class: 'btn-label' });
  const glyph = h('span', { class: 'btn-glyph' });
  const btn = h('button', { type: 'button', class: 'big' + (ask.recommendation && ask.recommendation.outcome === 'declined' ? '' : ' primary'), dataset: { primary: '' } }, glyph, label);
  btn.addEventListener('click', () => {
    const t = ta.value.trim();
    if (t) return submit(btn, ask, { outcome: 'other', note: t }, ctx);
    if (unread.length) {
      unread[0].scrollIntoView({ behavior: 'smooth', block: 'center' });
      toast('Read every line of what you approve first.');
      return;
    }
    submit(btn, ask, { outcome: 'approved' }, ctx);
  });
  const paint = () => {
    const words = !!ta.value.trim();
    label.textContent = words ? 'Send as a change' : 'Approve with ' + AUTH;
    glyph.replaceChildren(words ? icon('send') : authIcon());
    nothing.hidden = !words;
    btn.hidden = approved && !words;
    btn.classList.toggle('idle', !words && !!unread.length);
  };
  ta.addEventListener('input', paint);
  // A row counts once its start and its end have both been on the screen.
  const watch = (body) => {
    const marks = new Map([...body.querySelectorAll('.action tr')].map((tr) => [tr, new Set(tr.querySelectorAll('.mark'))]));
    unread = [...marks.keys()];
    const io = new IntersectionObserver((entries) => {
      for (const e of entries) {
        if (!e.isIntersecting) continue;
        io.unobserve(e.target);
        const tr = e.target.closest('tr');
        marks.get(tr).delete(e.target);
        if (!marks.get(tr).size) unread = unread.filter((x) => x !== tr);
      }
      if (!unread.length) io.disconnect();
      paint();
    }, { rootMargin: '-60px 0px -40px 0px' });
    marks.forEach((set) => set.forEach((m) => io.observe(m)));
    paint();
  };
  const el = h('section', { class: 'answer-wrap' }, h('form', { class: 'answer', onsubmit: (e) => e.preventDefault() }, ta, nothing, h('div', { class: 'extras' }, open)));
  const dock = h('div', { class: 'dock' }, h('div', { class: 'dock-inner' }, h('div', { class: 'dock-primary' }, btn), secondary(ask, ctx, again && again.outcome === 'declined')));
  paint();
  return { el, dock, watch, typed: () => (ta.value.trim() ? { outcome: 'other', note: ta.value } : null) };
}

// ---- Answering ----

// The inline inputs, and the dock: one primary button that always says
// what a tap will send, over the three ways to not answer yet.
function answerForm(ask, cur, spec, ctx) {
  const type = KNOWN_TYPES.has(spec.type) ? spec.type : 'unknown';
  const rule = fromNowOn(ask, ctx.draft && ctx.draft.r.always);
  const a2 = ask.assurance === 'A2';
  // What they had written before the Ask changed under them comes first.
  const draft = ctx.draft && ctx.draft.r;
  const kept = draft && draft.outcome === 'answered' ? draft.value : null;
  const ownDraft = draft && draft.outcome === 'other' ? draft.note : '';
  const rec = kept || recommendedValue(spec, cur.recommendation);
  // value is the answer in the form the Ask wants; the person's words go apart.
  const send = (btn, value, words) => submit(btn, ask, { outcome: 'answered', value, note: words || (noteBox && !noteBox.hidden && noteBox.value.trim()) || undefined, always: rule.get() }, ctx);
  const sendOwn = (btn, words) => submit(btn, ask, { outcome: 'other', note: words, always: rule.get() }, ctx);
  // What the form holds at the moment, for when the Ask changes under it.
  let chosen = () => null;
  let ownWords = () => '';
  let words = () => (noteBox && noteOn ? noteBox.value : '');
  const inputs = h('div', { class: 'inputs' });
  const primaries = [];
  // What an answer can carry but rarely does waits behind a small button, so
  // the screen holds only the answer itself. A button gives way to its box.
  const extras = h('div', { class: 'extras' });
  const extra = (label, onclick, cls = '') => {
    const b = h('button', { type: 'button', class: 'extra ' + cls }, icon('plus'), h('span', null, label));
    b.addEventListener('click', () => { haptic(); onclick(); });
    extras.append(b);
    return b;
  };

  const primary = (label, onclick, { ghost, glyph } = {}) => {
    const text = h('span', { class: 'btn-label' }, label);
    const btn = h('button', { type: 'button', class: ghost ? 'big' : 'primary big', dataset: ghost ? {} : { primary: '' } },
      a2 ? authIcon() : glyph ? icon(glyph) : null, text);
    btn.addEventListener('click', () => onclick(btn));
    btn.setLabel = (l) => { text.textContent = a2 ? l + ' with ' + AUTH : l; };
    btn.setLabel(label);
    primaries.push(btn);
    return btn;
  };
  // Every answer can carry a note: answers are often nuanced. Not an approval
  // from before 2.0, whose yes a note can't withhold.
  let noteBox = null;
  let noteOn = false;
  let noteFits = true; // not while the answer is the person's own text already
  const note = () => { noteBox = h('textarea', { rows: 2, placeholder: 'Your note', maxlength: 4000, 'aria-label': 'Your note', class: 'note', hidden: true }); if (draft && draft.outcome === 'answered' && draft.note) { noteBox.value = draft.note; noteOn = true; } return noteBox; };
  const noteBtn = extra('Add a note', () => { noteOn = true; paintNote(); noteBox.focus({ preventScroll: true }); });
  const paintNote = (fits = noteFits) => {
    noteFits = fits;
    if (noteBox) noteBox.hidden = !noteOn || !fits;
    noteBtn.hidden = !noteBox || noteOn || !fits || oldApproval(ask);
  };

  switch (type) {
    case 'choice': {
      const opts = spec.options || [];
      const recId = cur.recommendation && cur.recommendation.option;
      let sel = ownDraft ? OWN : kept && opts.some((o) => o.id === kept.option) ? kept.option : opts.some((o) => o.id === recId) ? recId : null;
      const texts = new Map();
      const ta0 = note();
      const list = h('div', { class: 'options', role: 'radiogroup' });
      const btn = primary('Choose an answer', (b) => {
        if (sel === OWN) {
          const t = texts.get(OWN).value.trim();
          if (!t) { texts.get(OWN).focus({ preventScroll: true }); toast('Type your answer first.'); return; }
          sendOwn(b, t);
          return;
        }
        const o = opts.find((x) => x.id === sel);
        if (!o) { list.scrollIntoView({ behavior: 'smooth', block: 'center' }); toast('Choose an answer first.'); return; }
        const ta = texts.get(o.id);
        const text = ta ? ta.value.trim() : '';
        if (o.text === 'required' && !text) { ta.focus({ preventScroll: true }); toast('Add the text this option needs.'); return; }
        send(b, { option: o.id }, text);
      });
      const paint = () => {
        for (const el of list.children) {
          const on = el.dataset.id === sel;
          el.classList.toggle('on', on);
          el.firstChild.setAttribute('aria-checked', String(on));
        }
        const o = opts.find((x) => x.id === sel);
        btn.setLabel(sel === OWN ? 'Send my answer' : o ? o.label : 'Choose an answer');
        btn.classList.toggle('idle', !o && sel !== OWN);
        // An option that needs its own text has its own box; every other
        // answer gets the shared note.
        paintNote(sel !== OWN && !(o && texts.has(o.id)));
      };
      for (const o of opts) {
        const ta = o.text === 'required' ? h('textarea', { rows: 2, placeholder: 'Say what you’d like instead', maxlength: 4000, class: 'opt-text' }) : null;
        if (ta) { texts.set(o.id, ta); if (kept && kept.option === o.id) ta.value = draft.note || ''; }
        const row = h('button', { type: 'button', class: 'option', role: 'radio', onclick: () => { if (sel !== o.id) haptic(); sel = o.id; paint(); if (ta) ta.focus({ preventScroll: true }); } },
          h('span', { class: 'option-text' },
            h('span', { class: 'option-label' }, o.label, o.id === recId ? h('span', { class: 'tag' }, 'Suggested') : null),
            o.description ? h('span', { class: 'desc' }, o.description) : null),
          h('span', { class: 'radio', 'aria-hidden': 'true' }, icon('check')));
        list.append(h('div', { class: 'option-wrap', dataset: { id: o.id } }, row, ta ? h('div', { class: 'option-more' }, ta) : null));
      }
      // The person's own answer, when none of the options says it.
      const own = h('textarea', { rows: 3, placeholder: 'Type your own answer', maxlength: 4000, class: 'opt-text own-text', 'aria-label': 'Your own answer' });
      own.value = ownDraft;
      texts.set(OWN, own);
      // Never two rows that read the same: the Ask may offer its own "Something else".
      const dup = opts.some((o) => /^something else$/i.test(String(o.label).trim()));
      const ownRow = h('button', { type: 'button', class: 'option', role: 'radio', onclick: () => { if (sel !== OWN) haptic(); sel = OWN; paint(); own.focus({ preventScroll: true }); } },
        h('span', { class: 'option-text' }, h('span', { class: 'option-label' }, dup ? 'Type your own answer' : 'Something else')),
        h('span', { class: 'radio', 'aria-hidden': 'true' }, icon('check')));
      list.append(h('div', { class: 'option-wrap own', dataset: { id: OWN } }, ownRow, h('div', { class: 'option-more' }, own)));
      inputs.append(list, ta0);
      chosen = () => (sel && sel !== OWN ? { option: sel } : null);
      ownWords = () => (sel === OWN ? own.value : '');
      words = () => (texts.has(sel) ? texts.get(sel).value : noteOn ? ta0.value : '');
      paint();
      break;
    }
    case 'confirm': {
      const ta = note();
      const noFirst = rec && rec.confirm === false;
      primary('No', (b) => send(b, { confirm: false }), { ghost: !noFirst });
      primary('Yes', (b) => send(b, { confirm: true }), { ghost: noFirst });
      inputs.append(ta);
      break;
    }
    case 'multi': {
      const picked = new Set(rec && rec.options ? rec.options : []);
      const recId = cur.recommendation && cur.recommendation.option;
      const boxes = (spec.options || []).map((o) => {
        const cb = h('input', { type: 'checkbox', value: o.id, checked: picked.has(o.id) });
        return [cb, h('label', { class: 'option check-option' }, cb, h('span', { class: 'option-text' }, h('span', { class: 'option-label' }, o.label, o.id === recId ? h('span', { class: 'tag' }, 'Suggested') : null), o.description ? h('span', { class: 'desc' }, o.description) : null))];
      });
      const ta = note();
      inputs.append(h('div', { class: 'options' }, boxes.map((b) => b[1])), ta);
      chosen = () => ({ options: boxes.filter((x) => x[0].checked).map((x) => x[0].value) });
      primary('Send', (b) => {
        const v = chosen();
        const needs = (spec.options || []).some((o) => o.text === 'required' && v.options.includes(o.id));
        if (needs && !ta.value.trim()) { ta.focus({ preventScroll: true }); toast('Add the text your choice needs.'); return; }
        send(b, v);
      }, { glyph: 'send' });
      break;
    }
    case 'text':
    case 'unknown': {
      const ta = h('textarea', { rows: 4, placeholder: spec.placeholder || 'Your answer', maxlength: 4000, required: true, 'aria-label': 'Your answer' });
      if (ownDraft || (rec && rec.text)) ta.value = ownDraft || rec.text;
      inputs.append(ta);
      if (type === 'unknown') ownWords = () => ta.value; else chosen = () => ({ text: ta.value });
      primary('Send', (b) => {
        if (!ta.value.trim()) { ta.focus({ preventScroll: true }); return; }
        if (type === 'unknown') sendOwn(b, ta.value.trim()); else send(b, { text: ta.value.trim() });
      }, { glyph: 'send' });
      break;
    }
    case 'number': {
      const inp = h('input', { type: 'number', class: 'hero-input', inputmode: 'decimal', step: 'any', placeholder: '0', min: spec.min ?? undefined, max: spec.max ?? undefined, 'aria-label': 'Number' });
      if (rec && typeof rec.number === 'number') inp.value = String(rec.number);
      const ta = note();
      inputs.append(inp, ta);
      chosen = () => (Number.isFinite(inp.valueAsNumber) ? { number: inp.valueAsNumber } : null);
      primary('Send', (b) => {
        const n = inp.valueAsNumber;
        if (!Number.isFinite(n) || !inp.checkValidity()) { inp.reportValidity(); return; }
        send(b, { number: n });
      }, { glyph: 'send' });
      break;
    }
    case 'amount': {
      const inp = h('input', { type: 'text', class: 'hero-input', inputmode: 'decimal', placeholder: '0' + MARK + '00', 'aria-label': 'Amount in ' + (spec.currency || '') });
      if (rec && rec.amount) inp.value = String(rec.amount).replace('.', MARK);
      const given = inp.value;
      // An amount left as it was suggested goes back exactly as the agent wrote it.
      const read = () => (given && inp.value === given ? String(rec.amount) : plainAmount(inp.value, spec.currency));
      const ta = note();
      inputs.append(h('label', { class: 'amount' }, h('span', { class: 'currency' }, spec.currency || ''), inp), ta);
      chosen = () => { const v = read(); return v ? { amount: v, currency: spec.currency } : null; };
      const btn = primary('Send', (b) => {
        const v = read();
        if (!v) { inp.focus({ preventScroll: true }); toast('Enter an amount like 1250' + MARK + '00'); return; }
        send(b, { amount: v, currency: spec.currency });
      }, { glyph: 'send' });
      // The button says the amount as it was understood, before it is sent.
      const paint = () => { const v = read(); btn.setLabel(v ? 'Send ' + money({ amount: v, currency: spec.currency }) : 'Send'); };
      inp.addEventListener('input', paint);
      paint();
      break;
    }
    case 'date': {
      const inp = h('input', { type: 'date', 'aria-label': 'Date' });
      if (rec && rec.date) inp.value = rec.date;
      const ta = note();
      inputs.append(inp, ta);
      chosen = () => (inp.value ? { date: inp.value } : null);
      primary('Send', (b) => {
        if (!inp.value) { inp.focus({ preventScroll: true }); return; }
        send(b, { date: inp.value });
      }, { glyph: 'send' });
      break;
    }
    case 'form': {
      const { el, read } = schemaForm(spec.schema || {}, rec && rec.fields);
      const ta = note();
      inputs.append(el, ta);
      chosen = () => ({ fields: read(true) });
      primary('Send', (b) => {
        const fields = read();
        if (fields) send(b, { fields });
      }, { glyph: 'send' });
      break;
    }
    case 'done': {
      // Typing here is an answer of its own, not a note on "I've done it":
      // once there is text, the button sends that text and says so.
      const ta = h('textarea', { rows: 2, placeholder: 'Or type your own answer', maxlength: 4000, class: 'note', 'aria-label': 'Your own answer, instead of I’ve done it' });
      inputs.append(ta);
      const btn = primary('I’ve done it', (b) => {
        const t = ta.value.trim();
        if (t) sendOwn(b, t); else send(b, { done: true });
      }, { glyph: 'check' });
      let glyph = btn.querySelector('svg');
      let typed = false;
      ta.addEventListener('input', () => {
        const on = !!ta.value.trim();
        if (on === typed) return;
        typed = on;
        btn.setLabel(on ? 'Send my answer' : 'I’ve done it');
        if (glyph && !a2) { const g = icon(on ? 'send' : 'check'); glyph.replaceWith(g); glyph = g; }
      });
      ownWords = () => ta.value;
      if (ownDraft) { ta.value = ownDraft; ta.dispatchEvent(new Event('input')); }
      break;
    }
    case 'none': {
      const ta = note();
      inputs.append(ta);
      primary('Got it', (b) => send(b, null), { glyph: 'check' });
      break;
    }
  }

  // Every other answer that offers set answers can be swapped for the
  // person's own words, {text} alone, when the offered ones don't fit.
  if (OWN_SWITCH.has(type) && ANSWERABLE_KINDS.includes(ask.kind)) {
    const std = h('div', { class: 'std-answer' }, [...inputs.childNodes]);
    const own = h('textarea', { rows: 3, placeholder: 'Type your own answer', maxlength: 4000, class: 'own-text', 'aria-label': 'Your own answer' });
    const ownWrap = h('div', { class: 'own-answer', hidden: true }, own);
    const stdPrimaries = primaries.slice();
    const ownBtn = primary('Send my answer', (b) => {
      const t = own.value.trim();
      if (!t) { own.focus({ preventScroll: true }); toast('Type your answer first.'); return; }
      sendOwn(b, t);
    }, { glyph: 'send' });
    ownBtn.hidden = true;
    // "None of these" only where there are answers to choose from.
    const offered = type === 'confirm' || type === 'multi';
    const toOwn = 'In my own words';
    const back = offered ? 'Use the suggested answers' : { number: 'Enter a number', amount: 'Enter an amount', date: 'Pick a date', form: 'Fill in the form' }[type];
    const link = extra(toOwn, () => setOwn(ownWrap.hidden), 'own-switch');
    const setOwn = (on) => {
      std.hidden = on;
      ownWrap.hidden = !on;
      ownBtn.hidden = !on;
      for (const b of stdPrimaries) b.hidden = on;
      link.lastChild.textContent = on ? back : toOwn;
      link.classList.toggle('on', on);
      paintNote(!on);
      pairing();
      if (on) own.focus({ preventScroll: true });
    };
    inputs.replaceChildren(std, ownWrap);
    ownWords = () => (ownWrap.hidden ? '' : own.value);
    if (ownDraft) { own.value = ownDraft; queueMicrotask(() => setOwn(true)); }
  }

  const canRule = lasts(ask);
  if (canRule) {
    const ruleBtn = extra('From now on', () => { ruleBtn.hidden = true; rule.open(); });
    ruleBtn.hidden = !!rule.get();
  }
  if (type !== 'choice') paintNote();
  const hasInputs = inputs.childNodes.length > 0;
  const el = hasInputs || canRule ? h('section', { class: 'answer-wrap' },
    // Yes or no is in the dock, and a notice needs no answer: nothing to head.
    type === 'confirm' || type === 'none' ? null : h('h3', { class: 'label' }, 'Your answer'),
    h('form', { class: 'answer', onsubmit: (e) => e.preventDefault() }, hasInputs ? inputs : null, canRule ? rule.el : null, extras)) : null;
  const dockPrimary = h('div', { class: 'dock-primary' }, primaries);
  function pairing() { dockPrimary.classList.toggle('pair', primaries.filter((b) => !b.hidden).length > 1); }
  pairing();
  const dock = h('div', { class: 'dock' },
    h('div', { class: 'dock-inner' },
      dockPrimary,
      ANSWERABLE_KINDS.includes(ask.kind) || ask.kind === 'task' ? secondary(ask, ctx) : null));
  let touched = !!ctx.draft;
  if (el) for (const e of ['input', 'click']) el.addEventListener(e, () => { touched = true; });
  const typed = () => {
    if (!touched) return null;
    const own = ownWords();
    return own.trim() ? { outcome: 'other', note: own, always: rule.get() } : { outcome: 'answered', value: chosen(), note: words() || undefined, always: rule.get() };
  };
  return { el, dock, typed };
}

// Can an answer here hold from now on? The agent has to speak 2.0 to take it.
const lasts = (ask) => !isOld(ask) && ask.mode === 'live';

// The lasting part of an answer, in the person's own words. The box starts
// empty: nothing is ever suggested as a rule.
function fromNowOn(ask, draft) {
  const ta = h('textarea', { rows: 2, placeholder: 'What should always hold?', maxlength: 1000, 'aria-label': 'From now on' });
  ta.value = draft || '';
  const el = h('div', { class: 'standing', hidden: !draft }, h('p', { class: 'desc' }, 'From now on'), ta, h('p', { class: 'desc' }, shortName(ask), ' writes this into its own instructions, and tells you when it has.'));
  return {
    el,
    open: () => { el.hidden = false; ta.focus({ preventScroll: true }); },
    get: () => ta.value.trim() || undefined,
  };
}

// Ask back, later, decline: each opens a sheet.
function secondary(ask, ctx, declined = false) {
  const askBack = () => sheet('Ask ' + shortName(ask) + ' a question', (close) => {
    const ta = h('textarea', { rows: 3, placeholder: 'What do you need to know first?', maxlength: 4000, autofocus: true });
    return [ta, h('button', { type: 'button', class: 'primary big', dataset: { sheetPrimary: '' }, onclick: (e) => {
      if (!ta.value.trim()) { ta.focus({ preventScroll: true }); return; }
      submit(e.currentTarget, ask, { outcome: 'question', note: ta.value.trim() }, ctx).then(close);
    } }, icon('reply'), 'Ask')];
  });
  const later = () => sheet('Remind me later', (close) => {
    const tomorrow7 = new Date(); tomorrow7.setDate(tomorrow7.getDate() + 1); tomorrow7.setHours(7, 0, 0, 0);
    const evening = new Date(); evening.setHours(18, 0, 0, 0);
    const opts = [['In an hour', new Date(Date.now() + 3600e3)], ['This evening', evening > new Date() ? evening : null], ['Tomorrow morning', tomorrow7]]
      .filter((o) => o[1] && (!ask.expires || o[1] < new Date(ask.expires)));
    const fmt = (d) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
    const ta = h('textarea', { rows: 2, placeholder: 'Add a note (optional)', maxlength: 4000, 'aria-label': 'Add a note (optional)' });
    return opts.length ? [ta, h('div', { class: 'menu' }, opts.map(([l, d]) => h('button', { type: 'button', class: 'menu-row', onclick: (e) => submit(e.currentTarget, ask, { outcome: 'deferred', until: d.toISOString().replace(/\.\d{3}Z$/, 'Z'), note: ta.value.trim() || undefined }, ctx).then(close) },
      h('span', null, l), h('span', { class: 'menu-detail' }, fmt(d)))))]
      : h('p', { class: 'sheet-text' }, 'It expires too soon to put off.');
  });
  const decline = () => sheet('Decline this?', (close) => {
    const ta = h('textarea', { rows: 2, placeholder: 'Why (optional)', maxlength: 4000, 'aria-label': 'Why (optional)' });
    const rule = fromNowOn(ask);
    const more = lasts(ask) ? h('button', { type: 'button', class: 'extra', onclick: () => { haptic(); more.hidden = true; rule.open(); } }, icon('plus'), h('span', null, 'From now on')) : null;
    return [h('p', { class: 'sheet-text' }, shortName(ask), ' is told you said no, and won’t go ahead.'), ta, rule.el, more ? h('div', { class: 'extras' }, more) : null,
      h('button', { type: 'button', class: 'danger big', dataset: { sheetPrimary: '' }, onclick: (e) => submit(e.currentTarget, ask, { outcome: 'declined', note: ta.value.trim() || undefined, always: rule.get() }, ctx).then(close) }, 'Decline')];
  });
  return h('div', { class: 'dock-secondary' },
    h('button', { type: 'button', class: 'quiet', onclick: askBack }, 'Ask back'),
    h('button', { type: 'button', class: 'quiet', onclick: later }, 'Later'),
    declined ? null : h('button', { type: 'button', class: 'quiet', onclick: decline }, 'Decline'));
}

// What a yes signs: everything that was on the screen, copied as the server
// gave it. What isn't there is null.
function approvalBytes(ask, rid, at) {
  const fu = ask.follow_up;
  return JSON.stringify({
    format: 'hilp-approval-1',
    ask: ask.id,
    revision: ask.revision,
    agent: ask.agent,
    principal: ask.principal,
    mode: ask.mode,
    expires: ask.expires,
    shown: {
      title: ask.title,
      detail: ask.detail ?? null,
      facts: ask.facts ?? null,
      recommendation: ask.recommendation ?? null,
      follow_up: fu ? { detail: fu.detail ?? null, facts: fu.facts ?? null } : null,
    },
    action: ask.action,
    response: rid,
    outcome: 'approved',
    at,
  });
}

// An answer in the 2027-01 form, for an approval made under it.
function oldBody(ask, r, at) {
  const words = r.note ? { text: r.note } : {};
  const value = r.outcome === 'other' ? words : r.until ? { until: r.until, ...words } : r.value || r.note ? { ...r.value, ...words } : null;
  return { outcome: r.outcome === 'other' ? 'answered' : r.outcome, value, at, follow_up: ask.state === 'input_required' && ask.follow_up ? ask.follow_up.id : null, standing_rule: null, proof: null };
}

// Called straight from a tap: the passkey prompt must start before any await
// that could end Safari's user activation.
function submit(btn, ask, r, ctx) {
  const rid = ulid();
  const at = nowUTCSeconds();
  let body;
  let signing = null;
  if (oldApproval(ask)) {
    body = oldBody(ask, r, at);
    if (ask.assurance === 'A2' && body.outcome === 'answered') signing = passkey.sign(passkey.oldResponsePayload(ask, ctx.principal, { ...body, rid }), ctx.passkeyIds || []);
  } else {
    body = { outcome: r.outcome, revision: ask.revision, value: r.value ?? null, note: r.note, until: r.until, always: r.always, at };
    if (approval(ask) && ask.state === 'answered' && last(ask)) body.replaces = last(ask).id;
    if (r.outcome === 'approved') {
      const bytes = approvalBytes(ask, rid, at);
      body.signed = b64url(utf8(bytes));
      signing = passkey.sign(bytes, ctx.passkeyIds || []);
    }
  }
  return busy(btn, Promise.resolve(signing).then((proof) => {
    if (proof) body.proof = proof;
    return enqueue(ask, { rid, json: JSON.stringify(body) }, { r, seen: snapshot(ask) });
  })
    .then((sent) => ctx.onAnswered && ctx.onAnswered({ outcome: r.outcome, signed: !!signing, agent: shortName(ask), sent }))
    .catch((e) => {
      if (e && e.name === 'NotAllowedError') toast('Cancelled. Nothing was sent.');
      else toast(e.message || String(e), 'error');
    }));
}

// MCP's flat elicitation schema.
function schemaForm(schema, initial) {
  const props = schema.properties || {};
  const req = new Set(schema.required || []);
  const init = initial || {};
  const inputs = [];
  const el = h('div', { class: 'schema group' }, Object.entries(props).map(([name, p]) => {
    const def = init[name] ?? p.default;
    let inp;
    if (p.enum) {
      inp = h('select', null, req.has(name) ? null : h('option', { value: '' }, 'Choose'), p.enum.map((v, i) => h('option', { value: String(v), selected: def === v }, (p.enumNames && p.enumNames[i]) || String(v))));
    } else if (p.type === 'boolean') {
      inp = toggle({ checked: !!def });
    } else if (p.type === 'number' || p.type === 'integer') {
      inp = h('input', { type: 'number', inputmode: p.type === 'integer' ? 'numeric' : 'decimal', step: p.type === 'integer' ? '1' : 'any', min: p.minimum ?? undefined, max: p.maximum ?? undefined, value: def ?? undefined });
    } else {
      const t = { email: 'email', uri: 'url', date: 'date', 'date-time': 'datetime-local' }[p.format] || 'text';
      inp = (p.maxLength || 0) > 200 ? h('textarea', { rows: 3, maxlength: p.maxLength }, def ?? null) : h('input', { type: t, minlength: p.minLength ?? undefined, maxlength: p.maxLength ?? undefined, value: def ?? undefined });
    }
    if (req.has(name) && p.type !== 'boolean') inp.required = true;
    inputs.push([name, p, inp]);
    const long = inp.tagName === 'TEXTAREA';
    return h('label', { class: 'cell' + (long ? ' stack' : '') },
      h('span', { class: 'cell-text' }, h('span', null, p.title || name, req.has(name) ? null : h('span', { class: 'optional' }, ' optional')), p.description ? h('span', { class: 'desc' }, p.description) : null),
      inp);
  }));
  // soFar: as it is at the moment, finished or not.
  const read = (soFar) => {
    const out = {};
    for (const [name, p, inp] of inputs) {
      if (!soFar && !inp.checkValidity()) { inp.reportValidity(); return null; }
      if (p.type === 'boolean') { out[name] = inp.checked; continue; }
      if (inp.value === '') continue;
      if (p.type === 'number' || p.type === 'integer') out[name] = Number(inp.value);
      else if (p.enum && typeof p.enum[0] === 'number') out[name] = Number(inp.value);
      else if (p.format === 'date-time' && !soFar) out[name] = new Date(inp.value).toISOString();
      else out[name] = inp.value;
    }
    return out;
  };
  return { el, read };
}

export async function principal() {
  const id = await kv.get('identity');
  return id && id.principal;
}
