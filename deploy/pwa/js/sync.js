// Keeping the inbox current: sync with long-polling while the app is open,
// the outbox of answers, and the events the screens listen to.
import { kv, asks, outbox } from './db.js';
import { call, get, ApiError, SignedOut } from './api.js';

export const events = new EventTarget();
const emit = (type, detail) => events.dispatchEvent(new CustomEvent(type, { detail }));

const OPEN = new Set(['delivered', 'seen', 'input_required']);
export const isOpen = (a) => OPEN.has(a.state);
// Put off until later: still open, but not waiting for the person now.
export const isLater = (a) => isOpen(a) && !!a.deferred_until && new Date(a.deferred_until) > new Date();
export const waits = (a) => isOpen(a) && !isLater(a);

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

const ending = new Set();
async function afterSync(data) {
  const open = (data.counts && data.counts.open) || 0;
  try { if (navigator.setAppBadge) open ? navigator.setAppBadge(open) : navigator.clearAppBadge(); } catch { /* not installed */ }
  // Answered, withdrawn or expired: take its notification away. The one that
  // says it was withdrawn (closed) has to stay up for a while: push.js, tidy.
  try {
    const reg = await navigator.serviceWorker?.getRegistration();
    if (!reg) return;
    for (const n of await reg.getNotifications()) {
      const id = n.data && n.data.ask;
      if (!id || n.data.closed || ending.has(id)) continue;
      const a = await asks.get(id);
      if (!a || waits(a)) continue;
      if (!['withdrawn', 'expired', 'resolved'].includes(a.state)) { n.close(); continue; }
      // The push that replaces this one comes at about the same time as this
      // sync, and closing works by tag, so closing now could close that one.
      ending.add(id);
      setTimeout(async () => {
        ending.delete(id);
        for (const m of await reg.getNotifications({ tag: n.tag })) if (!m.data || !m.data.closed) m.close();
      }, 5000);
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
        await poll(ctrl.signal);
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
    if (loop && loop.ctrl === ctrl) loop = null; // a restart has its own by now
  })();
}

// One long-poll, given up if it outlives the server's 30 seconds by far: a
// request that was open when iOS suspended the app can hang on a dead
// connection when it comes back, and the inbox then stays as it was, empty
// or stale, until the app is reloaded.
async function poll(signal) {
  const mine = new AbortController();
  const end = () => mine.abort();
  signal.addEventListener('abort', end);
  const timer = setTimeout(end, 45000);
  try {
    await syncOnce(30, mine.signal);
  } catch (e) {
    if (mine.signal.aborted && !signal.aborted) throw new Error('The server took too long to answer');
    throw e;
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', end);
  }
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
// retry sends the same bytes and the server records the answer once. draft is
// what the person chose and typed, for when the Ask changed under them. Returns
// 'sent', 'waiting' (the server is out of reach), 'changed' or 'failed'.
export async function enqueue(ask, body, draft) {
  for (const e of await outbox.all()) if (e.ask === ask.id && e.state === 'changed') await outbox.del(e.rid);
  return add({ rid: body.rid, ask: ask.id, title: ask.title, path: `/asks/${encodeURIComponent(ask.id)}/responses/${body.rid}`, body: body.json, draft });
}

export const enqueueTask = (id, body) => add({ rid: id, ask: id, title: body.title, path: '/tasks/' + id, body: JSON.stringify(body) });

async function add(entry) {
  Object.assign(entry, { created: Date.now(), state: 'sending' });
  await outbox.put(entry);
  emit('outbox');
  return flushOne(entry);
}

async function flushOne(e) {
  let result = 'sent';
  try {
    // One without a path was made by a version of the app that spoke 2027-01.
    const r = e.path ? await call('PUT', e.path, e.body) : await call('PUT', `/asks/${encodeURIComponent(e.ask)}/responses/${e.rid}`, e.body, { old: true });
    if (r.data && r.data.id) if (e.path) await asks.putMany([r.data]); else await syncOnce(0);
    await outbox.del(e.rid);
    emit('change');
  } catch (err) {
    if (err instanceof ApiError && err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) {
      // The server will never take this answer (answered on another device,
      // expired, a bad signature): keep it visible as failed, not retried.
      if (err.data && err.data.ask) await asks.putMany([err.data.ask]);
      result = err.code === 'changed' ? 'changed' : 'failed';
      await outbox.put({ ...e, state: result, error: messageFor(err) });
      if (err.status === 409) syncOnce(0).catch(() => {});
    } else {
      result = 'waiting';
      await outbox.put({ ...e, state: result, error: err.message });
    }
  }
  emit('outbox');
  return result;
}

// Refused for good: only the person can do something about it.
export const settled = (e) => e.state === 'failed' || e.state === 'changed';

export async function flushOutbox() {
  for (const e of await outbox.all()) if (!settled(e)) await flushOne(e);
}

export async function dismissFailed(rid) {
  await outbox.del(rid);
  emit('outbox');
}

export function messageFor(err) {
  switch (err.code) {
    case 'already_answered': return 'Already answered on another device.';
    case 'changed': return 'It changed after you answered. Read it again.';
    case 'used': return 'The agent had already used your last answer.';
    case 'closed': return 'It was closed before your answer arrived.';
    case 'signature_required': return 'This needs your passkey.';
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
