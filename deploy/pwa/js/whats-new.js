// "What's fixed": once, the next time the app is opened after a release that
// fixed something. The weekly code audit writes whats-new.json next to the app
// when it deploys fixes; no file, or no items, means nothing to show.
//
// {"id": "2026-12-13", "date": "2026-12-13", "title": "Fixed this week",
//  "items": [{"title": "…", "detail": "…"}]}
import { h, sheet, dayLabel } from './ui.js';
import { kv } from './db.js';

const URL_ = new URL('../whats-new.json', import.meta.url).pathname;
const SEEN = 'whatsNewSeen';
let checking = false;

export async function check() {
  if (checking || document.querySelector('.sheet-wrap')) return;
  checking = true;
  try {
    const r = await fetch(URL_, { cache: 'no-store' });
    if (!r.ok) return;
    const notes = await r.json();
    if (!notes || typeof notes.id !== 'string' || !Array.isArray(notes.items)) return;
    const items = notes.items.filter((i) => i && typeof i.title === 'string').slice(0, 20);
    if (!items.length || (await kv.get(SEEN)) === notes.id) return;
    await kv.set(SEEN, notes.id);
    sheet(typeof notes.title === 'string' ? notes.title : 'What’s fixed', (close) => [
      notes.date ? h('p', { class: 'sheet-text' }, dayLabel(notes.date)) : null,
      h('ul', { class: 'whats-new' }, items.map((i) => h('li', null,
        h('strong', null, i.title),
        typeof i.detail === 'string' && i.detail ? h('span', null, i.detail) : null))),
      h('button', { class: 'primary big', dataset: { sheetPrimary: '' }, onclick: close }, 'Got it'),
    ], { label: 'What’s fixed' });
  } catch {
    // Offline or a bad file: say nothing, try again next time.
  } finally {
    checking = false;
  }
}
