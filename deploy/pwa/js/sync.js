// Keeping the inbox current: sync with long-polling while the app is open,
// the outbox of answers, and the events the screens listen to.
import { kv, asks, outbox } from './db.js';
import { call, get, ApiError, SignedOut } from './api.js';

export const events = new EventTarget();
const emit = (type, detail) => events.dispatchEvent(new CustomEvent(type, { detail }));

const OPEN = new Set(['delivered', 'seen', 'input_required']);
export const isOpen = (a) => OPEN.has(a.state);

let loop = null;
let kick = null;

export async function syncOnce(timeout = 0, signal) {
  let more = true;
  while (more) {
    const cursor = await kv.get('cursor');
    const q = new URLSearchParams({ timeout: String(timeout) });
    if (cursor) q.set('since', cursor);
    let data;
    try {
      data = await get('/sync?' + q, { signal });
    } catch (e) {
      if (e instanceof ApiError && e.code === 'bad_cursor') { await kv.del('cursor'); await asks.clear(); continue; }
      throw e;
    }
    if (data.asks && data.asks.length) await asks.putMany(data.asks);
    for (const k of ['settings', 'devices', 'agents', 'policies']) if (data[k] !== undefined) await kv.set(k, data[k]);
    await kv.set('cursor', data.cursor);
    await kv.set('counts', data.counts || { open: 0 });
    await kv.set('last_sync', Date.now());
    more = !!data.more;
    timeout = 0;
    emit('change', data);
    await afterSync(data);
  }
}

async function afterSync(data) {
  const open = (data.counts && data.counts.open) || 0;
  try { if (navigator.setAppBadge) open ? navigator.setAppBadge(open) : navigator.clearAppBadge(); } catch { /* not installed */ }
  // Answered elsewhere, withdrawn or expired: take its notification away.
  try {
    const reg = await navigator.serviceWorker?.getRegistration();
    if (!reg) return;
    const shown = await reg.getNotifications();
    for (const n of shown) {
      const id = n.data && n.data.ask;
      if (!id) continue;
      const a = await asks.get(id);
      if (a && !isOpen(a)) n.close();
    }
  } catch { /* notifications unavailable */ }
}

// Long-poll while the page is visible; stop when it is hidden (iOS suspends
// the page anyway). Errors back off up to a minute.
export function start() {
  if (loop) { kick && kick(); return; }
  const ctrl = new AbortController();
  loop = { ctrl };
  (async () => {
    let backoff = 2000;
    await flushOutbox().catch(() => {});
    while (!ctrl.signal.aborted) {
      try {
        await syncOnce(30, ctrl.signal);
        emit('status', { online: true });
        backoff = 2000;
        await flushOutbox();
      } catch (e) {
        if (ctrl.signal.aborted) break;
        if (e instanceof SignedOut) { emit('signedout'); break; }
        if (e instanceof ApiError && e.code === 'device_unverified') { emit('unverified'); break; }
        emit('status', { online: false, error: e.message });
        await new Promise((r) => { const t = setTimeout(r, backoff); kick = () => { clearTimeout(t); r(); }; });
        kick = null;
        backoff = Math.min(backoff * 2, 60000);
      }
    }
    loop = null;
  })();
}

export function stop() {
  if (loop) { loop.ctrl.abort(); loop = null; }
}

export function restart() {
  stop();
  start();
}

// ---- Answers ----

// The response id, `at` and any proof are fixed when the person taps, so a
// retry sends the same bytes and the server records the answer once.
export async function enqueue(ask, body) {
  const entry = { rid: body.rid, ask: ask.id, title: ask.title, body: body.json, created: Date.now(), state: 'sending' };
  await outbox.put(entry);
  emit('outbox');
  await flushOne(entry);
}

async function flushOne(e) {
  try {
    const r = await call('PUT', `/asks/${encodeURIComponent(e.ask)}/responses/${e.rid}`, e.body);
    if (r.data && r.data.id) await asks.putMany([r.data]);
    await outbox.del(e.rid);
    emit('change');
  } catch (err) {
    if (err instanceof ApiError && err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) {
      // The server will never take this answer (answered on another device,
      // expired, a bad signature): keep it visible as failed, not retried.
      await outbox.put({ ...e, state: 'failed', error: messageFor(err) });
      if (err.status === 409) syncOnce(0).catch(() => {});
    } else {
      await outbox.put({ ...e, state: 'waiting', error: err.message });
    }
  }
  emit('outbox');
}

export async function flushOutbox() {
  for (const e of await outbox.all()) if (e.state !== 'failed') await flushOne(e);
}

export async function dismissFailed(rid) {
  await outbox.del(rid);
  emit('outbox');
}

export function messageFor(err) {
  switch (err.code) {
    case 'already_answered': return 'Already answered on another device.';
    case 'expired': return 'It expired before your answer arrived.';
    case 'not_answerable': return 'It can no longer be answered.';
    case 'assurance_required': return 'This needs your passkey.';
    case 'bad_signature': return 'The server did not accept the passkey signature.';
    case 'device_unverified': return 'This device is not verified yet.';
    default: return err.message;
  }
}

if (typeof window !== 'undefined') {
  window.addEventListener('online', () => { flushOutbox().catch(() => {}); kick && kick(); });
}
