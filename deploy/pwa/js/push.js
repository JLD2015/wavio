// Web Push (VAPID). On iPhone and iPad it works only in the app added to the
// Home Screen (iOS 16.4 and later), and permission must be asked from a tap.
import { call, discover } from './api.js';
import { unb64url, b64url } from './enc.js';

// True when notifications are allowed but this device stopped receiving
// them and needs a tap to turn them back on.
let lost = false;
export const isLost = () => lost;
export const isOff = () => turnedOff();
export const events = new EventTarget();
// Set when the person turned notifications off here, so a launch doesn't
// subscribe again behind their back.
const OFF = 'hilp-push-off';
const turnedOff = () => { try { return localStorage.getItem(OFF) === '1'; } catch { return false; } };
const setOff = (v) => { try { v ? localStorage.setItem(OFF, '1') : localStorage.removeItem(OFF); } catch { /* private mode */ } };

export function status() {
  const standalone = matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
  const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
  const supported = 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window;
  return {
    standalone,
    ios,
    supported,
    needsInstall: ios && !standalone,
    permission: 'Notification' in window ? Notification.permission : 'unsupported',
  };
}

export async function vapidKey() {
  const cfg = await discover();
  if (cfg.web_push && cfg.web_push.vapid_public_key) return cfg.web_push.vapid_public_key;
  const { data } = await call('GET', '/push/vapid');
  return data.public_key;
}

// Call from a tap. The key is fetched beforehand and passed in.
export async function enable(key) {
  const perm = await Notification.requestPermission();
  if (perm !== 'granted') throw new Error(perm === 'denied' ? 'Notifications are blocked for this app in Settings.' : 'Notifications were not allowed.');
  const reg = await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (sub && sub.options && sub.options.applicationServerKey && b64url(sub.options.applicationServerKey) !== key) {
    await sub.unsubscribe();
    sub = null;
  }
  if (!sub) sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: unb64url(key) });
  const r = await registerPusher(sub);
  setOff(false);
  if (lost) { lost = false; events.dispatchEvent(new Event('change')); }
  return r;
}

export async function registerPusher(sub) {
  const j = sub.toJSON();
  const { data } = await call('PUT', '/pushers', {
    kind: 'webpush',
    app_id: 'hilp-pwa',
    url: j.endpoint,
    keys: { p256dh: j.keys.p256dh, auth: j.keys.auth },
  });
  return data;
}

// On every launch, as the spec asks: re-register the current subscription.
// If notifications are allowed but the browser has no subscription, it was
// lost: Safari drops one without a word (after pushes it counted as silent),
// and the server then keeps a dead endpoint that Apple still accepts, so
// nothing arrives until the app is opened. Subscribe again; where that needs
// a tap (iPhone), report it so the app can ask for one.
export async function refresh() {
  lost = false;
  if (!('serviceWorker' in navigator) || !('PushManager' in window) || Notification.permission !== 'granted' || turnedOff()) return null;
  const reg = await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (!sub) {
    const key = await vapidKey(); // offline: throws, and says nothing was lost
    try {
      sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: unb64url(key) });
    } catch {
      lost = true;
      events.dispatchEvent(new Event('change'));
      return null;
    }
  }
  return registerPusher(sub);
}

// Close the "No longer needed" notifications the service worker left in
// place of withdrawn Asks (it must not close them itself: sw.js, closeAsk).
// Only while the app is in view, and only once a notification has been up for
// STAYS: closed any sooner, its push could count as a silent one.
const STAYS = 5000;
let later = null;
export async function tidy() {
  if (!('serviceWorker' in navigator) || document.visibilityState !== 'visible') return;
  const reg = await navigator.serviceWorker.ready;
  let wait = 0;
  for (const n of await reg.getNotifications()) {
    if (!n.data || !n.data.closed) continue;
    const left = Math.min(STAYS, (n.data.at || 0) + STAYS - Date.now());
    if (left > 0) wait = Math.max(wait, left); else n.close();
  }
  clearTimeout(later);
  if (wait) later = setTimeout(() => tidy().catch(() => {}), wait);
}

export async function disable() {
  const reg = await navigator.serviceWorker.ready;
  const sub = await reg.pushManager.getSubscription();
  setOff(true);
  if (lost) { lost = false; events.dispatchEvent(new Event('change')); }
  if (!sub) return;
  try {
    const { data } = await call('GET', '/pushers');
    for (const p of data.pushers || []) if (p.url === sub.endpoint) await call('DELETE', '/pushers/' + encodeURIComponent(p.id));
  } finally {
    await sub.unsubscribe();
  }
}
