// HILP service worker: the app shell offline, Web Push, notification taps.
// A classic script (not a module) so every browser with Web Push runs it.
const VERSION = 'hilp-pwa-25';
const BASE = new URL('./', self.registration.scope).pathname; // "/app/"
const SHELL = [
  '', 'index.html', 'app.css', 'manifest.webmanifest',
  'js/app.js', 'js/api.js', 'js/ask.js', 'js/db.js', 'js/enc.js', 'js/icons.js', 'js/passkey.js', 'js/push.js', 'js/sync.js', 'js/task.js', 'js/ui.js', 'js/whats-new.js',
  'icons/icon-192.png', 'icons/icon-512.png', 'icons/badge-96.png',
].map((p) => BASE + p);

self.addEventListener('install', (e) => {
  e.waitUntil(caches.open(VERSION).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting()));
});

self.addEventListener('activate', (e) => {
  e.waitUntil(caches.keys()
    .then((keys) => Promise.all(keys.filter((k) => k !== VERSION).map((k) => caches.delete(k))))
    .then(() => self.clients.claim()));
});

// Only the app's own files are cached. The Client API, sign-in and discovery
// always go to the network.
self.addEventListener('fetch', (e) => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== location.origin || !url.pathname.startsWith(BASE)) return;
  if (url.pathname === BASE + 'whats-new.json') return; // always fresh, never cached
  if (e.request.mode === 'navigate') {
    e.respondWith(fetch(e.request).catch(() => caches.match(BASE + 'index.html')));
    return;
  }
  e.respondWith(caches.open(VERSION).then(async (c) => {
    const hit = await c.match(e.request);
    const net = fetch(e.request).then((r) => { if (r.ok) c.put(e.request, r.clone()); return r; });
    if (hit) { e.waitUntil(net.catch(() => {})); return hit; }
    return net;
  }));
});

// Every push shows a notification: Safari revokes the subscription of a site
// that receives pushes without showing one, so the server sends none silently.
self.addEventListener('push', (e) => {
  let d = {};
  try { d = e.data ? e.data.json() : {}; } catch { d = {}; }
  const open = d.counts && typeof d.counts.open === 'number' ? d.counts.open : null;
  if (d.event === 'closed') { e.waitUntil(closeAsk(d, open)); return; }
  const critical = d.urgency === 'critical';
  const reminder = d.event === 'reminder';
  const { title, body } = notificationText(d, critical, reminder);
  e.waitUntil(Promise.all([
    shown(d, title, {
      body,
      tag: d.ask || 'hilp',
      renotify: true,
      requireInteraction: critical,
      silent: d.urgency === 'low',
      icon: BASE + 'icons/icon-192.png',
      badge: BASE + 'icons/badge-96.png',
      data: { ask: d.ask || null },
    }),
    open !== null && self.navigator.setAppBadge ? (open ? self.navigator.setAppBadge(open) : self.navigator.clearAppBadge()).catch(() => {}) : null,
    self.clients.matchAll({ type: 'window' }).then((cs) => cs.forEach((c) => c.postMessage({ type: 'push', ask: d.ask }))),
  ]));
});

// Show it, then tell the server that it was shown: until then, the server
// counts it as not seen by anyone.
async function shown(d, title, options) {
  await self.registration.showNotification(title, options);
  if (d.receipt) await fetch(d.receipt, { method: 'POST', credentials: 'omit' }).catch(() => {});
}

// The agent withdrew the Ask (it no longer needs an answer), or it expired:
// replace its notification and update the badge. The replacement stays on
// screen: Safari counts a push whose notification is closed at once as a
// silent push, and after about three it revokes the subscription without a
// word, so notifications stop until the app is opened and they are turned
// back on. The app closes these replacements while it is open, once they have
// been up for some seconds, or else the next time it opens (push.js, tidy).
async function closeAsk(d, open) {
  const tag = d.ask || 'hilp';
  const why = { answered: 'Answered', resolved: 'Done', expired: 'Expired' }[d.closed_as] || 'No longer needed';
  await shown(d, d.agent || 'Wavio', {
    body: d.title ? why + ': ' + d.title : why + '. Nothing to do.',
    tag, silent: true, renotify: false,
    icon: BASE + 'icons/icon-192.png', badge: BASE + 'icons/badge-96.png', data: { ask: d.ask || null, closed: true, at: Date.now() },
  });
  if (open !== null && self.navigator.setAppBadge) {
    await (open ? self.navigator.setAppBadge(open) : self.navigator.clearAppBadge()).catch(() => {});
  }
  const cs = await self.clients.matchAll({ type: 'window' });
  cs.forEach((c) => c.postMessage({ type: 'push', ask: d.ask }));
}

// What the notification says. With lock_screen "title" the server sends the
// agent's name and the Ask's kind, and its title unless the Ask is private
// (a sensitive fact, or an approval of a payment or other action):
//   "Otto (accounting)" / "Approve the Fernhill year-end close"
//   "Otto (accounting)" / "Needs your approval"
// With "generic", only that something is waiting.
const KIND_TEXT = {
  question: 'Has a question for you',
  approval: 'Needs your approval',
  request: 'Needs something from you',
  notice: 'Has an update for you',
  alert: 'Sent you an alert',
};

// Something the person said didn't take: worth a notification of its own.
const FAILED_TEXT = { unused: 'Did not use your approval in time', rule_not_kept: 'Did not take on what you want from now on' };

function notificationText(d, critical, reminder) {
  if (FAILED_TEXT[d.event]) return { title: d.agent || 'Wavio', body: d.agent ? FAILED_TEXT[d.event] + (d.title ? ': ' + d.title : '') : 'An agent ' + FAILED_TEXT[d.event].replace(/^D/, 'd') };
  if (!d.agent && d.title) return { title: critical ? 'Wavio: urgent' : 'Wavio', body: (reminder ? 'Reminder: ' : '') + d.title };
  if (!d.agent) {
    return {
      title: critical ? 'Wavio: urgent' : 'Wavio',
      body: critical ? 'Something urgent is waiting for you' : reminder ? 'Something is still waiting for you' : 'Something is waiting for you',
    };
  }
  let body = d.title || KIND_TEXT[d.kind] || 'Is waiting for you';
  if (reminder) body = 'Reminder: ' + body;
  return { title: (critical ? 'Urgent: ' : '') + d.agent, body };
}

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const ask = e.notification.data && e.notification.data.ask;
  const target = BASE + (ask ? '#/ask/' + encodeURIComponent(ask) : '');
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((cs) => {
    for (const c of cs) {
      if (new URL(c.url).pathname.startsWith(BASE)) {
        c.postMessage({ type: 'open', ask });
        return c.focus();
      }
    }
    return self.clients.openWindow(target);
  }));
});

// The browser rotated the subscription: tell an open page to register it.
self.addEventListener('pushsubscriptionchange', (e) => {
  e.waitUntil(self.clients.matchAll({ type: 'window' }).then((cs) => cs.forEach((c) => c.postMessage({ type: 'push' }))));
});
