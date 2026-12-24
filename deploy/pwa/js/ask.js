// One Ask: the card in the list, and the full view with its answer.
import { h, relative, when, toast, busy, sheet, toggle, ago, haptic, unbroken } from './ui.js';
import { icon, seal, voice } from './icons.js';
import { ulid, nowUTCSeconds } from './enc.js';
import { kv } from './db.js';
import { enqueue, isOpen } from './sync.js';
import * as passkey from './passkey.js';

// What the agent is doing, as the second half of a sentence that starts with its name.
const SAYS = { question: 'asks', approval: 'needs your approval', request: 'asks you to do this', notice: 'lets you know', alert: 'raised an alert' };
const URGENCY_RANK = { critical: 0, normal: 1, low: 2 };
const KNOWN_TYPES = new Set(['confirm', 'choice', 'multi', 'text', 'number', 'amount', 'date', 'form', 'none', 'done']);
const ANSWERABLE_KINDS = ['question', 'approval', 'request'];
// The person's own answer, {text} alone, in place of the offered ones: a
// "Something else" row on a choice, a switch on these other types.
const OWN = ':own';
// A request ('done') has no switch: its one box is the person's own answer,
// and the button follows what is in it.
const OWN_SWITCH = new Set(['confirm', 'multi', 'number', 'amount', 'date', 'form']);

// What the passkey prompt will ask for on this device, for button labels.
// iPhones with a home button are shorter than 812 points and use Touch ID.
const AUTH = /iPhone/.test(navigator.userAgent) && Math.max(screen.width, screen.height) >= 812 ? 'Face ID' : 'passkey';
const authIcon = () => icon(AUTH === 'Face ID' ? 'faceid' : 'key');

export function sortAsks(list) {
  return list.slice().sort((a, b) =>
    (URGENCY_RANK[a.urgency] ?? 1) - (URGENCY_RANK[b.urgency] ?? 1) ||
    new Date(a.expires) - new Date(b.expires) ||
    new Date(b.created) - new Date(a.created));
}

const kindOf = (ask) => (SAYS[ask.kind] ? ask.kind : 'notice');
const agentInfo = (ask) => ask.agent_info || { name: ask.agent, id: ask.agent, operator: (ask.agent || '').split('@')[1] };
export const agentName = (ask) => { const i = agentInfo(ask); return i.name || i.id || 'The agent'; };
// "Otto (servers)" is "Otto" in a sentence.
const shortName = (ask) => agentName(ask).replace(/\s*\(.*\)\s*$/, '') || agentName(ask);

export const face = (ask) => h('span', { class: 'face' }, voice(agentInfo(ask).id || agentName(ask)));

function stateLine(ask) {
  switch (ask.state) {
    case 'answered': return 'Answered, waiting for ' + shortName(ask);
    case 'input_required': return shortName(ask) + ' asked something more';
    case 'resolved': return 'Done' + (ask.resolution && ask.resolution.result === 'not_done' ? ' (not done)' : ask.resolution && ask.resolution.result === 'partly_done' ? ' (partly done)' : '');
    case 'expired': return 'Expired';
    case 'withdrawn': return 'Withdrawn by ' + shortName(ask);
    default: return null;
  }
}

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
function describeValue(spec, v) {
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

function describeMain(spec, v) {
  if (v.option) return optionLabel(spec, v.option);
  if (v.options) return v.options.map((o) => optionLabel(spec, o)).join(', ') || 'None';
  if ('confirm' in v) return v.confirm ? 'Yes' : 'No';
  if (v.amount) return money(v);
  if ('number' in v) return String(v.number);
  if (v.date) return v.date;
  if (v.done) return 'Done';
  if (v.fields) return Object.entries(v.fields).map(([k, x]) => k + ': ' + x).join(', ');
  if (v.until) return 'Until ' + when(v.until);
  return null;
}

function recommendationLabel(spec, rec) {
  if (!rec) return '';
  if (rec.option) return optionLabel(spec, rec.option);
  return describeValue(spec, recommendedValue(spec, rec));
}

// ---- The card in a list ----

// What you said, for a row under Done.
function yourAnswer(ask) {
  const r = (ask.responses || []).at(-1);
  if (!r) return '';
  if (r.outcome === 'declined') return 'You declined';
  if (r.outcome !== 'answered') return '';
  return 'You: ' + (describeValue(ask.answer || {}, r.value) || 'Got it');
}

// A row: whose it is, what it asks, and one line that reads as a sentence
// ("Otto (servers) suggests Restart now"). `hero` is the first in line: the
// same Ask, large, on ink.
export function card(ask, pending, { hero = false, on = false } = {}) {
  const cur = ask.state === 'input_required' && ask.follow_up ? ask.follow_up : ask;
  const open = isOpen(ask) && !pending;
  const rec = open ? recommendationLabel(cur.answer || ask.answer || {}, cur.recommendation) : '';
  const critical = open && ask.urgency === 'critical';
  const who = h('span', { class: 'who' }, agentName(ask));
  const test = ask.mode === 'test' ? h('span', { class: 'tag test' }, 'TEST') : null;
  const line = pending ? [h('span', { class: 'pending' + (pending === 'Not sent' ? ' failed' : '') }, pending)]
    : !open ? [['expired', 'withdrawn'].includes(ask.state) ? stateLine(ask) : [yourAnswer(ask), ask.resolution && ask.resolution.text].filter(Boolean).join(' · ') || stateLine(ask)]
      : [critical && !hero ? h('span', { class: 'urgent' }, 'Urgent · ') : null, hero ? null : who,
        cur !== ask ? (hero ? 'Asked something more' : ' asked something more')
          : rec ? [hero ? 'Suggests ' : ' suggests ', h('b', null, rec)]
            : hero ? ask.topic || '' : ask.topic ? ' · ' + ask.topic : ''];
  const key = open && ask.assurance === 'A2' ? h('span', { class: 'needs-key', role: 'img', 'aria-label': 'Signed with ' + (AUTH === 'passkey' ? 'your passkey' : AUTH) }, authIcon()) : null;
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
    else out.push([key, typeof v === 'string' ? visible(v) : JSON.stringify(v)]);
  }
  return out;
}
const visible = (s) => s.replace(/[\p{Cc}\p{Cf}]/gu, (c) => '⟨U+' + c.codePointAt(0).toString(16).toUpperCase().padStart(4, '0') + '⟩');

// "erpnext.period-close" reads as "Period close" in "erpnext".
function humanType(t) {
  const parts = String(t).split('.');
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
    h('table', null, flatten(ask.action.params).map(([k, v]) => h('tr', null, h('th', { scope: 'row' }, k), h('td', null, v)))),
    h('div', { class: 'digest', title: ask.action.digest }, icon('lock'),
      h('span', null, ask.assurance === 'A2' ? 'You sign exactly this · ' : 'Bound to exactly this · ', h('code', null, String(ask.action.digest).replace(/^sha-256=/, '').slice(0, 10) + '…'))));
}

function responsesBlock(ask, ctx) {
  const list = ask.responses || [];
  if (!list.length && !ask.resolution && !ask.withdrawal) return null;
  const spec = ask.answer || {};
  const verb = { answered: 'You answered', declined: 'You declined', deferred: 'You put it off', question: 'You asked back' };
  const glyph = { answered: 'check', declined: 'x', deferred: 'moon', question: 'reply' };
  return h('section', { class: 'timeline' },
    h('h3', { class: 'label' }, 'What happened'),
    list.map((r) => h('div', { class: 'event e-' + r.outcome },
      h('span', { class: 'event-dot' }, icon(glyph[r.outcome] || 'check')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, verb[r.outcome] || r.outcome),
        describeValue(spec, r.value) ? h('div', { class: 'event-value' }, describeValue(spec, r.value)) : null,
        r.standing_rule ? h('div', { class: 'rule' }, icon('rule'), h('span', null, 'From now on: ' + r.standing_rule.text)) : null,
        h('div', { class: 'source' }, [when(r.at), r.device_name || (ctx.deviceNames && ctx.deviceNames[r.device])].filter(Boolean).join(' · '),
          r.assurance === 'A2' ? h('span', { class: 'signed' }, icon('lock'), 'Signed with a passkey') : null)))),
    ask.resolution ? h('div', { class: 'event e-resolution r-' + ask.resolution.result },
      h('span', { class: 'event-dot' }, icon(ask.resolution.result === 'not_done' ? 'x' : 'check')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, 'What ' + shortName(ask) + ' did'),
        h('div', { class: 'event-value' }, ask.resolution.text || ask.resolution.result))) : null,
    ask.withdrawal ? h('div', { class: 'event e-withdrawn' },
      h('span', { class: 'event-dot' }, icon('x')),
      h('div', { class: 'event-body' },
        h('div', { class: 'event-kicker' }, 'Withdrawn by ' + shortName(ask)),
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

// Returns the scrolling body and the dock of actions pinned under it.
export function view(ask, ctx) {
  const fu = ask.state === 'input_required' && ask.follow_up ? ask.follow_up : null;
  const cur = fu || ask;
  const spec = cur.answer || ask.answer || { type: 'none' };
  const answerable = isOpen(ask) && !ctx.pending;
  const st = stateLine(ask);
  const i = agentInfo(ask);
  const k = kindOf(ask);
  const form = answerable ? answerForm(ask, cur, spec, ctx) : null;

  const body = h('article', { class: 'ask' + (ask.urgency === 'critical' && answerable ? ' critical' : '') + (ask.mode === 'test' ? ' is-test' : '') },
    ask.mode === 'test' ? h('div', { class: 'test-banner' }, h('strong', null, 'TEST'), ' An answer here can never authorize a live action.') : null,
    h('header', { class: 'ask-head' }, face(ask),
      h('div', { class: 'ask-from' },
        h('div', { class: 'says' }, h('strong', { class: 'agent-name' }, i.name || i.id), ' ' + (fu ? 'asks something more' : SAYS[k])),
        h('div', { class: 'agent-sub' },
          h('span', { class: 'verified', title: 'Your server authenticated this agent' }, seal(), i.operator || 'verified'),
          ask.topic ? h('span', { class: 'topic' }, ask.topic) : null))),
    ask.also_for && ask.also_for.length ? h('div', { class: 'also' }, 'Also asked by ', ask.also_for.map((a) => a.name || a.id).join(', '), '. One answer goes to all.') : null,
    fu ? h('details', { class: 'original' }, h('summary', null, h('span', null, 'Original: ' + ask.title), icon('down')), facts(ask.facts)) : null,
    h('h1', null, unbroken(cur.title)),
    h('div', { class: 'meta' },
      ask.urgency === 'critical' ? h('span', { class: 'tag critical' }, 'Urgent') : null,
      ask.urgency === 'low' ? h('span', null, 'When you have time') : null,
      ctx.pending ? h('span', { class: 'pending' + (ctx.pending === 'Not sent' ? ' failed' : '') }, ctx.pending) : st && !fu ? h('span', { class: 'state s-' + ask.state }, st) : null,
      expiryNote(ask)),
    // An approval shows what it authorizes before any button that signs it:
    // the passkey sheet can't show the action.
    actionBlock(ask),
    recommendationCard(ask, cur, spec),
    cur.facts && cur.facts.length ? h('section', { class: 'context' }, h('h3', { class: 'label' }, 'What ' + shortName(ask) + ' knows'), facts(cur.facts)) : null,
    !fu && ask.detail ? h('details', { class: 'detail' }, h('summary', null, h('span', null, 'Details'), icon('down')), h('pre', null, ask.detail)) : null,
    form ? form.el : null,
    responsesBlock(ask, ctx),
    h('footer', null, 'Asked ', when(ask.created), ask.expires ? [h('br'), 'Expires ', when(ask.expires)] : null));

  return { body, dock: form ? form.dock : null };
}

// ---- Answering ----

// The inline inputs, and the dock: one primary button that always says
// what a tap will send, over the three ways to not answer yet.
function answerForm(ask, cur, spec, ctx) {
  const type = KNOWN_TYPES.has(spec.type) ? spec.type : 'unknown';
  const rule = standingRule(ask);
  const a2 = ask.assurance === 'A2';
  const rec = recommendedValue(spec, cur.recommendation);
  const send = (btn, value, outcome = 'answered') => submit(btn, ask, cur, { outcome, value, standing_rule: rule.get() }, ctx);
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
  // Every answer can carry a note (value.text): answers are often nuanced.
  let noteBox = null;
  let noteOn = false;
  let noteFits = true; // not while the answer is the person's own text already
  const note = () => { noteBox = h('textarea', { rows: 2, placeholder: 'Your note', maxlength: 4000, 'aria-label': 'Your note', class: 'note', hidden: true }); return noteBox; };
  const noteBtn = extra('Add a note', () => { noteOn = true; paintNote(); noteBox.focus({ preventScroll: true }); });
  const paintNote = (fits = noteFits) => {
    noteFits = fits;
    if (noteBox) noteBox.hidden = !noteOn || !fits;
    noteBtn.hidden = !noteBox || noteOn || !fits;
  };
  const withNote = (ta, v) => {
    const t = ta.value.trim();
    return t ? { ...(v || {}), text: t } : v;
  };

  switch (type) {
    case 'choice': {
      const opts = spec.options || [];
      const recId = cur.recommendation && cur.recommendation.option;
      let sel = opts.some((o) => o.id === recId) ? recId : null;
      const texts = new Map();
      const ta0 = note();
      const list = h('div', { class: 'options', role: 'radiogroup' });
      const btn = primary('Choose an answer', (b) => {
        if (sel === OWN) {
          const t = texts.get(OWN).value.trim();
          if (!t) { texts.get(OWN).focus({ preventScroll: true }); toast('Type your answer first.'); return; }
          send(b, { text: t });
          return;
        }
        const o = opts.find((x) => x.id === sel);
        if (!o) { list.scrollIntoView({ behavior: 'smooth', block: 'center' }); toast('Choose an answer first.'); return; }
        const ta = texts.get(o.id) || ta0;
        const text = ta.value.trim();
        if (o.text === 'required' && !text) { ta.focus({ preventScroll: true }); toast('Add the text this option needs.'); return; }
        send(b, text ? { option: o.id, text } : { option: o.id });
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
        if (ta) texts.set(o.id, ta);
        const row = h('button', { type: 'button', class: 'option', role: 'radio', onclick: () => { if (sel !== o.id) haptic(); sel = o.id; paint(); if (ta) ta.focus({ preventScroll: true }); } },
          h('span', { class: 'option-text' },
            h('span', { class: 'option-label' }, o.label, o.id === recId ? h('span', { class: 'tag' }, 'Suggested') : null),
            o.description ? h('span', { class: 'desc' }, o.description) : null),
          h('span', { class: 'radio', 'aria-hidden': 'true' }, icon('check')));
        list.append(h('div', { class: 'option-wrap', dataset: { id: o.id } }, row, ta ? h('div', { class: 'option-more' }, ta) : null));
      }
      // The person's own answer, when none of the options says it.
      const own = h('textarea', { rows: 3, placeholder: 'Type your own answer', maxlength: 4000, class: 'opt-text own-text', 'aria-label': 'Your own answer' });
      texts.set(OWN, own);
      // Never two rows that read the same: the Ask may offer its own "Something else".
      const dup = opts.some((o) => /^something else$/i.test(String(o.label).trim()));
      const ownRow = h('button', { type: 'button', class: 'option', role: 'radio', onclick: () => { if (sel !== OWN) haptic(); sel = OWN; paint(); own.focus({ preventScroll: true }); } },
        h('span', { class: 'option-text' }, h('span', { class: 'option-label' }, dup ? 'Type your own answer' : 'Something else')),
        h('span', { class: 'radio', 'aria-hidden': 'true' }, icon('check')));
      list.append(h('div', { class: 'option-wrap own', dataset: { id: OWN } }, ownRow, h('div', { class: 'option-more' }, own)));
      inputs.append(list, ta0);
      paint();
      break;
    }
    case 'confirm': {
      const ta = note();
      const v = (c) => (ta.value.trim() ? { confirm: c, text: ta.value.trim() } : { confirm: c });
      const noFirst = rec && rec.confirm === false;
      primary('No', (b) => send(b, v(false)), { ghost: !noFirst });
      primary('Yes', (b) => send(b, v(true)), { ghost: noFirst });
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
      primary('Send', (b) => {
        const v = { options: boxes.filter((x) => x[0].checked).map((x) => x[0].value) };
        const needs = (spec.options || []).some((o) => o.text === 'required' && v.options.includes(o.id));
        if (needs && !ta.value.trim()) { ta.focus({ preventScroll: true }); toast('Add the text your choice needs.'); return; }
        send(b, withNote(ta, v));
      }, { glyph: 'send' });
      break;
    }
    case 'text':
    case 'unknown': {
      const ta = h('textarea', { rows: 4, placeholder: spec.placeholder || 'Your answer', maxlength: 4000, required: true, 'aria-label': 'Your answer' });
      if (rec && rec.text) ta.value = rec.text;
      inputs.append(ta);
      primary('Send', (b) => {
        if (!ta.value.trim()) { ta.focus({ preventScroll: true }); return; }
        send(b, { text: ta.value.trim() });
      }, { glyph: 'send' });
      break;
    }
    case 'number': {
      const inp = h('input', { type: 'number', class: 'hero-input', inputmode: 'decimal', step: 'any', placeholder: '0', min: spec.min ?? undefined, max: spec.max ?? undefined, 'aria-label': 'Number' });
      if (rec && typeof rec.number === 'number') inp.value = String(rec.number);
      const ta = note();
      inputs.append(inp, ta);
      primary('Send', (b) => {
        const n = inp.valueAsNumber;
        if (!Number.isFinite(n) || !inp.checkValidity()) { inp.reportValidity(); return; }
        send(b, withNote(ta, { number: n }));
      }, { glyph: 'send' });
      break;
    }
    case 'amount': {
      const inp = h('input', { type: 'text', class: 'hero-input', inputmode: 'decimal', placeholder: '0.00', pattern: '^\\d+(\\.\\d{1,4})?$', 'aria-label': 'Amount in ' + (spec.currency || '') });
      if (rec && rec.amount) inp.value = String(rec.amount);
      const ta = note();
      inputs.append(h('label', { class: 'amount' }, h('span', { class: 'currency' }, spec.currency || ''), inp), ta);
      primary('Send', (b) => {
        const v = inp.value.replace(/[\s,]/g, '');
        if (!/^\d+(\.\d{1,4})?$/.test(v)) { inp.focus({ preventScroll: true }); toast('Enter an amount like 1250.00'); return; }
        send(b, withNote(ta, { amount: v, currency: spec.currency }));
      }, { glyph: 'send' });
      break;
    }
    case 'date': {
      const inp = h('input', { type: 'date', 'aria-label': 'Date' });
      if (rec && rec.date) inp.value = rec.date;
      const ta = note();
      inputs.append(inp, ta);
      primary('Send', (b) => {
        if (!inp.value) { inp.focus({ preventScroll: true }); return; }
        send(b, withNote(ta, { date: inp.value }));
      }, { glyph: 'send' });
      break;
    }
    case 'form': {
      const { el, read } = schemaForm(spec.schema || {}, rec && rec.fields);
      const ta = note();
      inputs.append(el, ta);
      primary('Send', (b) => {
        const fields = read();
        if (fields) send(b, withNote(ta, { fields }));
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
        send(b, t ? { text: t } : { done: true });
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
      break;
    }
    case 'none': {
      const ta = note();
      inputs.append(ta);
      primary('Got it', (b) => send(b, withNote(ta, null)), { glyph: 'check' });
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
      send(b, { text: t });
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
  }

  const canRule = ANSWERABLE_KINDS.includes(ask.kind) || type === 'unknown';
  if (canRule) {
    const ruleBtn = extra('Make it a rule', () => { ruleBtn.hidden = true; rule.open(); });
  }
  paintNote();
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
      ANSWERABLE_KINDS.includes(ask.kind) ? secondary(ask, cur, ctx) : null));
  return { el, dock };
}

function standingRule(ask) {
  const ta = h('textarea', { rows: 2, placeholder: 'From now on… (for example: always restart it above 90%)', maxlength: 1000, 'aria-label': 'The standing rule' });
  const el = h('div', { class: 'standing', hidden: true }, ta, h('p', { class: 'desc' }, 'So ', shortName(ask), ' needn’t ask again about ', ask.topic || 'this', '.'));
  return {
    el,
    open: () => { el.hidden = false; ta.focus({ preventScroll: true }); },
    get: () => (ta.value.trim() ? { text: ta.value.trim() } : null),
  };
}

// Ask back, later, decline: each opens a sheet.
function secondary(ask, cur, ctx) {
  const askBack = () => sheet('Ask ' + shortName(ask) + ' a question', (close) => {
    const ta = h('textarea', { rows: 3, placeholder: 'What do you need to know first?', maxlength: 4000, autofocus: true });
    return [ta, h('button', { type: 'button', class: 'primary big', dataset: { sheetPrimary: '' }, onclick: (e) => {
      if (!ta.value.trim()) { ta.focus({ preventScroll: true }); return; }
      submit(e.currentTarget, ask, cur, { outcome: 'question', value: { text: ta.value.trim() } }, ctx).then(close);
    } }, icon('reply'), 'Ask')];
  });
  const later = () => sheet('Remind me later', (close) => {
    const tomorrow7 = new Date(); tomorrow7.setDate(tomorrow7.getDate() + 1); tomorrow7.setHours(7, 0, 0, 0);
    const evening = new Date(); evening.setHours(18, 0, 0, 0);
    const opts = [['In an hour', new Date(Date.now() + 3600e3)], ['This evening', evening > new Date() ? evening : null], ['Tomorrow morning', tomorrow7]]
      .filter((o) => o[1] && o[1] < new Date(ask.expires));
    const fmt = (d) => d.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
    const ta = h('textarea', { rows: 2, placeholder: 'Add a note (optional)', maxlength: 4000, 'aria-label': 'Add a note (optional)' });
    const value = (d) => {
      const v = { until: d.toISOString().replace(/\.\d{3}Z$/, 'Z') };
      if (ta.value.trim()) v.text = ta.value.trim();
      return v;
    };
    return opts.length ? [ta, h('div', { class: 'menu' }, opts.map(([l, d]) => h('button', { type: 'button', class: 'menu-row', onclick: (e) => submit(e.currentTarget, ask, cur, { outcome: 'deferred', value: value(d) }, ctx).then(close) },
      h('span', null, l), h('span', { class: 'menu-detail' }, fmt(d)))))]
      : h('p', { class: 'sheet-text' }, 'It expires too soon to put off.');
  });
  const decline = () => sheet('Decline this?', (close) => {
    const ta = h('textarea', { rows: 2, placeholder: 'Why (optional)', maxlength: 4000 });
    return [h('p', { class: 'sheet-text' }, shortName(ask), ' is told you said no, and won’t go ahead.'), ta,
      h('button', { type: 'button', class: 'danger big', dataset: { sheetPrimary: '' }, onclick: (e) => submit(e.currentTarget, ask, cur, { outcome: 'declined', value: ta.value.trim() ? { text: ta.value.trim() } : null }, ctx).then(close) }, 'Decline')];
  });
  return h('div', { class: 'dock-secondary' },
    h('button', { type: 'button', class: 'quiet', onclick: askBack }, 'Ask back'),
    h('button', { type: 'button', class: 'quiet', onclick: later }, 'Later'),
    h('button', { type: 'button', class: 'quiet', onclick: decline }, 'Decline'));
}

// Called straight from a tap: for A2 the passkey prompt must start before
// any await that could end Safari's user activation.
function submit(btn, ask, cur, r, ctx) {
  const rid = ulid();
  const at = nowUTCSeconds();
  const followUp = cur !== ask ? cur.id : null;
  const body = { outcome: r.outcome, value: r.value === undefined ? null : r.value, at, follow_up: followUp, standing_rule: r.standing_rule || null, proof: null };
  const needsProof = ask.assurance === 'A2' && r.outcome === 'answered';
  let p;
  if (needsProof) {
    const payload = passkey.responsePayload(ask, ctx.principal, { ...body, rid });
    p = passkey.sign(payload, ctx.passkeyIds || []).then((proof) => { body.proof = proof; });
  } else {
    p = Promise.resolve();
  }
  return busy(btn, p.then(() => enqueue(ask, { rid, json: JSON.stringify(body) }))
    .then(() => ctx.onAnswered && ctx.onAnswered({ outcome: r.outcome, signed: needsProof, agent: shortName(ask) }))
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
      inp = (p.maxLength || 0) > 200 ? h('textarea', { rows: 3, maxlength: p.maxLength }) : h('input', { type: t, minlength: p.minLength ?? undefined, maxlength: p.maxLength ?? undefined, value: def ?? undefined });
    }
    if (req.has(name) && p.type !== 'boolean') inp.required = true;
    inputs.push([name, p, inp]);
    const long = inp.tagName === 'TEXTAREA';
    return h('label', { class: 'cell' + (long ? ' stack' : '') },
      h('span', { class: 'cell-text' }, h('span', null, p.title || name, req.has(name) ? null : h('span', { class: 'optional' }, ' optional')), p.description ? h('span', { class: 'desc' }, p.description) : null),
      inp);
  }));
  const read = () => {
    const out = {};
    for (const [name, p, inp] of inputs) {
      if (!inp.checkValidity()) { inp.reportValidity(); return null; }
      if (p.type === 'boolean') { out[name] = inp.checked; continue; }
      if (inp.value === '') continue;
      if (p.type === 'number' || p.type === 'integer') out[name] = Number(inp.value);
      else if (p.enum && typeof p.enum[0] === 'number') out[name] = Number(inp.value);
      else if (p.format === 'date-time') out[name] = new Date(inp.value).toISOString();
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
