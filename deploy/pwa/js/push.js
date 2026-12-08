// Web Push (VAPID). On iPhone and iPad it works only in the app added to the
// Home Screen (iOS 16.4 and later), and permission must be asked from a tap.
import { call, discover } from './api.js';
import { unb64url, b64url } from './enc.js';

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
  return registerPusher(sub);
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
export async function refresh() {
  if (!('serviceWorker' in navigator) || Notification.permission !== 'granted') return null;
  const reg = await navigator.serviceWorker.ready;
  const sub = await reg.pushManager.getSubscription();
  return sub ? registerPusher(sub) : null;
}

export async function disable() {
  const reg = await navigator.serviceWorker.ready;
  const sub = await reg.pushManager.getSubscription();
  if (!sub) return;
  try {
    const { data } = await call('GET', '/pushers');
    for (const p of data.pushers || []) if (p.url === sub.endpoint) await call('DELETE', '/pushers/' + encodeURIComponent(p.id));
  } finally {
    await sub.unsubscribe();
  }
}
