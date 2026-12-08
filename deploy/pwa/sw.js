// HILP service worker: the app shell offline, Web Push, notification taps.
// A classic script (not a module) so every browser with Web Push runs it.
const VERSION = 'hilp-pwa-6';
const BASE = new URL('./', self.registration.scope).pathname; // "/app/"
const SHELL = [
  '', 'index.html', 'app.css', 'manifest.webmanifest',
  'js/app.js', 'js/api.js', 'js/ask.js', 'js/db.js', 'js/enc.js', 'js/icons.js', 'js/passkey.js', 'js/push.js', 'js/sync.js', 'js/ui.js',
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
  const critical = d.urgency === 'critical';
  const reminder = d.event === 'reminder';
  const title = d.title ? d.title : (critical ? 'Wavio: urgent' : 'Wavio');
  const body = d.title ? (reminder ? 'Still waiting for your answer' : 'Waiting for your answer')
    : (critical ? 'Something urgent is waiting for you' : reminder ? 'Something is still waiting for you' : 'Something is waiting for you');
  e.waitUntil(Promise.all([
    self.registration.showNotification(title, {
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
