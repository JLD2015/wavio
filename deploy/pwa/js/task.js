// The person starts: a task for an agent, just this once, or something that
// should hold from now on (which is also how a rule is changed or ended).
import { h, sheet, toast, busy } from './ui.js';
import { icon } from './icons.js';
import { ulid } from './enc.js';
import { kv, asks } from './db.js';
import { VERSION } from './api.js';
import { enqueueTask, events } from './sync.js';

let agents = []; // kept at hand, because a tap can't wait for the database
export async function load() {
  agents = ((await kv.get('agents')) || []).filter((a) => a.allowed && a.enabled !== false && a.version === VERSION);
}
events.addEventListener('change', () => load().catch(() => {}));

export const takesRules = (id) => agents.some((a) => a.id === id);
export const canStart = () => agents.length > 0;

const nameOf = (a) => a.name || a.id;
const short = (a) => nameOf(a).replace(/\s*\(.*\)\s*$/, '') || nameOf(a);

// The first line is the title; what doesn't fit goes under it.
function split(text) {
  const [first, ...rest] = text.split('\n');
  const line = first.trim();
  if (line.length <= 200) return { title: line, detail: rest.join('\n').trim() || null };
  return { title: line.slice(0, 199).trimEnd() + '…', detail: text };
}

export async function taskSheet({ agent, topic, always = false } = {}) {
  const earlier = await asks.all();
  const usable = (a, lasting) => (lasting ? [...new Set([...earlier.filter((x) => x.agent === a.id).map((x) => x.topic).filter(Boolean), ...(a.task_topics || [])])].sort() : a.task_topics || []);
  sheet(always ? 'Change or end this' : 'New task', (close) => {
    let lasting = always || !agents.some((a) => usable(a, false).length);
    const who = h('select', { 'aria-label': 'Agent' });
    const where = h('select', { 'aria-label': 'About' });
    const ta = h('textarea', { rows: 3, maxlength: 4000, autofocus: true, 'aria-label': 'What should it do' });
    const hint = h('p', { class: 'desc' });
    const once = h('input', { type: 'radio', name: 'lasting', checked: !lasting });
    const ever = h('input', { type: 'radio', name: 'lasting', checked: lasting });
    const mode = h('div', { class: 'chips' }, [[once, 'Just this once'], [ever, 'From now on']].map(([i, l]) => h('label', { class: 'chip' }, i, h('span', null, l))));
    const whoRow = h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, 'Agent'), who);
    const whereRow = h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, 'About'), where);
    const pick = () => agents.find((a) => a.id === who.value);
    const paint = (first) => {
      const list = agents.filter((a) => lasting || usable(a, false).length);
      const was = first ? agent : who.value;
      who.replaceChildren(...list.map((a) => h('option', { value: a.id, selected: a.id === was }, nameOf(a))));
      const a = pick();
      const topics = a ? usable(a, lasting) : [];
      if (first && topic && !topics.includes(topic)) topics.unshift(topic);
      const at = first ? topic : where.value;
      where.replaceChildren(...topics.map((t) => h('option', { value: t, selected: t === at }, t)));
      whoRow.hidden = !!agent || list.length < 2;
      whereRow.hidden = !!agent || topics.length < 2;
      ta.maxLength = lasting ? 1000 : 4000;
      ta.placeholder = agent ? 'What should hold instead? Or: stop doing this.' : lasting ? 'What should always hold?' : 'What should ' + (a ? short(a) : 'it') + ' do?';
      hint.textContent = !a ? '' : lasting ? short(a) + ' writes this into its own instructions, and tells you when it has.' : short(a) + ' picks it up at its next run. It still asks before anything that needs your approval.';
    };
    who.addEventListener('change', () => paint());
    once.addEventListener('change', () => { lasting = false; paint(); });
    ever.addEventListener('change', () => { lasting = true; paint(); });
    paint(true);
    return [
      always || !agents.some((a) => usable(a, false).length) ? null : mode,
      ta,
      h('div', { class: 'group' }, whoRow, whereRow),
      hint,
      h('button', { type: 'button', class: 'primary big', dataset: { sheetPrimary: '' }, onclick: (e) => {
        const text = ta.value.trim();
        const a = pick();
        if (!text || !a) { ta.focus({ preventScroll: true }); return; }
        const body = { agent: a.id, ...(where.value ? { topic: where.value } : {}), ...split(lasting ? 'From now on: ' + text.replace(/\s*\n\s*/g, ' ') : text), ...(lasting ? { always: text } : {}) };
        if (lasting) body.detail = null;
        busy(e.currentTarget, enqueueTask(ulid(), body)).then((sent) => {
          close();
          if (sent !== 'failed') toast(sent === 'sent' ? 'Sent to ' + short(a) + '.' : 'Not sent yet. It goes when your server answers.');
        });
      } }, icon('send'), 'Send'),
    ];
  });
}
