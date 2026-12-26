// IndexedDB, shared by the page and the service worker.
//   kv:     tokens, config, cursor, settings, devices, agents, policies, me, ...
//   asks:   Ask views by id
//   outbox: answers waiting to reach the server, by response id
const NAME = 'hilp';
let dbp;

function open() {
  if (!dbp) {
    dbp = new Promise((resolve, reject) => {
      const req = indexedDB.open(NAME, 1);
      req.onupgradeneeded = () => {
        const db = req.result;
        db.createObjectStore('kv');
        db.createObjectStore('asks', { keyPath: 'id' });
        db.createObjectStore('outbox', { keyPath: 'rid' });
      };
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => reject(req.error);
    });
  }
  return dbp;
}

function tx(store, mode, fn) {
  return open().then((db) => new Promise((resolve, reject) => {
    const t = db.transaction(store, mode);
    const s = t.objectStore(store);
    let result;
    Promise.resolve(fn(s)).then((r) => { result = r; });
    t.oncomplete = () => resolve(result);
    t.onerror = () => reject(t.error);
    t.onabort = () => reject(t.error);
  }));
}

const req2p = (r) => new Promise((res, rej) => { r.onsuccess = () => res(r.result); r.onerror = () => rej(r.error); });

export const kv = {
  get: (k) => tx('kv', 'readonly', (s) => req2p(s.get(k))),
  set: (k, v) => tx('kv', 'readwrite', (s) => { s.put(v, k); }),
  del: (k) => tx('kv', 'readwrite', (s) => { s.delete(k); }),
};

export const asks = {
  all: () => tx('asks', 'readonly', (s) => req2p(s.getAll())),
  get: (id) => tx('asks', 'readonly', (s) => req2p(s.get(id))),
  putMany: (list) => tx('asks', 'readwrite', (s) => { for (const a of list) s.put(a); }),
  clear: () => tx('asks', 'readwrite', (s) => { s.clear(); }),
};

export const outbox = {
  all: () => tx('outbox', 'readonly', (s) => req2p(s.getAll())),
  put: (e) => tx('outbox', 'readwrite', (s) => { s.put(e); }),
  del: (rid) => tx('outbox', 'readwrite', (s) => { s.delete(rid); }),
  clear: () => tx('outbox', 'readwrite', (s) => { s.clear(); }),
};

// Clears what the app keeps about the person who signs out. Answers of theirs
// that were not sent yet are set aside under their address, where nothing
// shows or sends them until that person signs in here again: restore.
const LEFT = 'left:';

export async function wipe(principal) {
  const left = principal ? await outbox.all() : [];
  await tx('kv', 'readwrite', async (s) => {
    for (const k of await req2p(s.getAllKeys())) if (!String(k).startsWith(LEFT)) s.delete(k);
    if (left.length) s.put(left, LEFT + principal);
  });
  await asks.clear();
  await outbox.clear();
}

export async function restore(principal) {
  const left = await kv.get(LEFT + principal);
  if (!left) return;
  for (const e of left) await outbox.put(e);
  await kv.del(LEFT + principal);
}
