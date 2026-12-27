// The HILP web app: screens and routing.
import { h, mount, toast, when, relative, busy, shortKey, sheet, toggle, dayLabel, haptic } from './ui.js';
import { icon, mark, wave } from './icons.js';
import { kv, asks as askStore, outbox } from './db.js';
import * as api from './api.js';
import * as sync from './sync.js';
import * as passkey from './passkey.js';
import * as push from './push.js';
import { card, view as askView, sortAsks, agentName, face } from './ask.js';
import * as whatsNew from './whats-new.js';
import * as task from './task.js';

const root = document.getElementById('app');
const BASE = new URL('../', import.meta.url).pathname;
let me = null;

// ---- Boot ----

async function boot() {
  if ('serviceWorker' in navigator) navigator.serviceWorker.register(BASE + 'sw.js', { scope: BASE }).catch(() => {});
  navigator.serviceWorker?.addEventListener('message', (e) => {
    if (e.data && e.data.type === 'push') { sync.restart(); push.tidy().catch(() => {}); }
    if (e.data && e.data.type === 'open' && e.data.ask) location.hash = '#/ask/' + e.data.ask;
  });

  if (location.pathname === BASE + 'callback') {
    mount(root, splash('Signing you in…'));
    try {
      await api.finishSignIn(new URLSearchParams(location.search));
      history.replaceState(null, '', BASE + '#/');
    } catch (e) {
      history.replaceState(null, '', BASE + '#/');
      return signInScreen(e.message);
    }
  }

  if (!(await api.signedIn())) return signInScreen();
  await start();
}

async function start() {
  await api.settleVersion().catch(() => {});
  try {
    const r = await api.get('/me');
    me = r;
    await kv.set('me', r);
  } catch (e) {
    if (e instanceof api.SignedOut) return signInScreen();
    me = await kv.get('me'); // offline: carry on with what we know
    if (!me) return mount(root, splash(null, errorBox('Can’t reach your server: ' + e.message, () => start())));
  }
  await passkey.prepare().catch(() => {});
  if (me.device.status !== 'verified') return setupScreen();
  sync.start();
  push.refresh().catch(() => {});
  push.tidy().catch(() => {});
  route();
  setTimeout(() => whatsNew.check(), 800);
}

sync.events.addEventListener('signedout', () => { sync.stop(); signInScreen('You were signed out. Sign in again.'); });
sync.events.addEventListener('unverified', () => { sync.stop(); start(); });
sync.events.addEventListener('change', () => rerender());
push.events.addEventListener('change', () => renderStatus());
document.addEventListener('visibilitychange', () => { if (document.visibilityState === 'visible' && me) push.tidy().catch(() => {}); });
sync.events.addEventListener('outbox', () => rerender());
sync.events.addEventListener('status', (e) => { online = e.detail.online; statusText = e.detail.error || ''; renderStatus(); });
document.addEventListener('visibilitychange', () => {
  if (!me || me.device.status !== 'verified') return;
  // Back on screen: always a fresh sync. iOS may suspend the app without the
  // page ever being told it was hidden, leaving the old long-poll hanging.
  if (document.visibilityState === 'visible') { sync.restart(); rerender(); whatsNew.check(); } else sync.stop();
});
// Restored from the back-forward cache, or the window comes back to the front.
window.addEventListener('pageshow', (e) => { if (e.persisted && me && me.device.status === 'verified') sync.restart(); });
window.addEventListener('hashchange', () => route());

// iOS only shows :active styles when a touch listener exists.
document.addEventListener('touchstart', () => {}, { passive: true });

// The on-screen keyboard. Safari shortens the visible part of the page and
// slides it over a page that keeps its size, so an Ask and a sheet take the
// visible part's own height and place: what is fixed in them can't move while
// the person scrolls, and the send button sits on the keyboard.
if (window.visualViewport) {
  const vv = window.visualViewport;
  const root_ = document.documentElement;
  const fit = () => {
    const open = window.innerHeight - vv.height > 80;
    root_.classList.toggle('kb-open', open);
    root_.style.setProperty('--vv-h', open ? vv.height + 'px' : '100dvh');
    root_.style.setProperty('--vv-top', open ? vv.offsetTop + 'px' : '0px');
  };
  vv.addEventListener('resize', () => { fit(); reveal(); });
  vv.addEventListener('scroll', fit);
}

// Bring the box being typed in between the bar and the send button, with the
// answer it belongs to when both fit. Nothing moves if it is in view already.
function reveal(behavior = 'smooth') {
  const el = document.activeElement;
  const main = el && el.matches('textarea, input') && el.closest('.ask-pane main');
  if (!main) return;
  const room = { top: main.getBoundingClientRect().top + parseFloat(getComputedStyle(main).scrollPaddingTop), bottom: main.getBoundingClientRect().bottom - 38 };
  let r = (el.closest('.option-wrap, .amount, .cell') || el).getBoundingClientRect();
  if (r.height > room.bottom - room.top) r = el.getBoundingClientRect();
  const by = r.bottom > room.bottom ? r.bottom - room.bottom : Math.min(0, r.top - room.top);
  if (Math.abs(by) > 1) main.scrollBy({ top: by, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : behavior });
}
document.addEventListener('focusin', () => requestAnimationFrame(() => reveal()));
document.addEventListener('input', () => reveal('auto')); // the box grows with the text

let online = true;
let statusText = '';
let current = null;
let page = null;        // the screen on show: '', 'history', 'settings' or 'ask'
let lastTab = '';       // the list an Ask was opened from
let animate = null;     // how the next route change moves: 'push', 'pop', 'next' or 'tab'
let trail = [];         // the in-app screens under this one, as hashes
const skipped = new Set(); // passed over with "more", until the list is seen again
const scrolls = {};     // where each screen was scrolled to

// On a wide screen (an iPad, a Mac) the list stays beside the Ask.
const wide = matchMedia('(min-width: 900px)');
wide.addEventListener('change', () => { if (page !== null) route(); });

function rerender() {
  if (current && current.refresh) current.refresh();
}

const here = () => location.hash || '#/';

// Swap this screen for another: tabs, and the next Ask after an answer. Back
// still goes where it would have gone.
function swap(hash, how) {
  animate = how;
  trail.pop();
  history.replaceState(null, '', hash);
  route();
}

function back(parent) {
  animate = 'pop';
  if (trail.length > 1) history.back(); else swap(parent, 'pop');
}

// In-app taps move like a native app: a screen pushes in from the right, back
// pops it, tabs cross-fade. System gestures (the iOS edge swipe) already
// animate, so anything not started by a tap here just swaps.
document.addEventListener('click', (e) => {
  const a = e.target.closest && e.target.closest('a[href^="#/"]');
  if (!a || e.defaultPrevented || e.metaKey || e.ctrlKey) return;
  const to = a.getAttribute('href');
  if (a.classList.contains('back')) { e.preventDefault(); back(to); } else if (a.closest('.tabs') || (wide.matches && page === 'ask' && to.startsWith('#/ask/'))) {
    e.preventDefault();
    if (to !== here()) swap(to, 'tab');
  } else animate = 'push';
});

function route() {
  if (!me || me.device.status !== 'verified') return;
  const now = here();
  const [, p, arg] = now.slice(1).split('/');
  const next = p === 'ask' && arg ? 'ask' : ['history', 'settings'].includes(p) ? p : '';
  const how = animate;
  animate = null;
  const from = trail.at(-1);
  if (page !== null && from) scrolls[from] = window.scrollY;
  const side = document.querySelector('.side');
  const sideTop = side ? side.scrollTop : 0;
  if (trail.at(-2) === now) trail.pop(); else if (from !== now) trail.push(now);
  if (next === '' || next === 'history') lastTab = next;
  if (next === '') skipped.clear();
  document.querySelectorAll('.sheet-wrap').forEach((s) => s.remove());

  const draw = async () => {
    page = next;
    if (next === 'ask') await askScreen(decodeURIComponent(arg));
    else if (next === 'settings') await settingsScreen(arg || '');
    else await listScreen();
    window.scrollTo(0, next === 'ask' ? 0 : scrolls[now] || 0);
    const s = document.querySelector('.side');
    if (s) s.scrollTop = sideTop;
  };
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (how && document.startViewTransition && !reduce) {
    document.documentElement.dataset.nav = wide.matches ? 'tab' : how;
    const t = document.startViewTransition(draw);
    t.finished.finally(() => { delete document.documentElement.dataset.nav; });
  } else draw();
}

// ---- Layout ----

// A centred, chrome-free screen: sign-in, set-up, loading.
function splash(text, ...body) {
  return h('main', { class: 'splash' },
    h('div', { class: 'splash-mark' }, mark()),
    text ? h('p', { class: 'splash-text' }, text) : null,
    ...body);
}

// The two lists, Waiting and Done, share one frame. The wave comes in from the
// left and ends at you, the dot: that is Settings. It runs while something
// waits, runs harder when it can't wait, and lies flat when nothing does.
function listFrame(...body) {
  const tab = (href, name, id, extra) => h('a', { href, class: lastTab === id ? 'on' : '', 'aria-current': lastTab === id ? 'page' : null }, name, extra);
  return h('div', { class: 'frame' },
    h('header', { class: 'line' },
      h('div', { class: 'line-wave' }, wave()),
      h('a', { class: 'you', href: '#/settings', 'aria-label': 'You and settings' }, h('span', null, initial()))),
    h('div', { class: 'headline' }, h('h1', { id: 'title' }), h('p', { id: 'subtitle' })),
    h('div', { id: 'status' }),
    ...body,
    h('nav', { class: 'tabs', 'aria-label': 'Lists' },
      tab('#/', 'Waiting', '', h('span', { class: 'tab-count', id: 'tab-badge', hidden: true })),
      tab('#/history', 'Done', 'history')));
}

const initial = () => (me.principal.name || me.principal.id).trim().charAt(0).toUpperCase();

function headline(title, sub, urgent = false) {
  const t = document.getElementById('title');
  if (!t) return;
  t.textContent = title;
  t.classList.toggle('urgent', urgent);
  document.getElementById('subtitle').textContent = sub;
}

// A setting's name moves into the bar once its large title has scrolled under it.
window.addEventListener('scroll', () => {
  const t = document.querySelector('.page-title');
  if (t) document.querySelector('.nav-title').classList.toggle('show', t.getBoundingClientRect().bottom < document.querySelector('header.nav').offsetHeight - 12);
}, { passive: true });

// A screen over the lists: a bar with the way back, and what is on it.
function navBar(parent, label, title, trailing) {
  return h('header', { class: 'nav' },
    h('a', { class: 'back', href: parent, 'aria-label': 'Back to ' + label }, icon('back')),
    title,
    h('span', { class: 'nav-end' }, trailing));
}

async function renderStatus() {
  const el = document.getElementById('status');
  const last = await kv.get('last_sync');
  const stale = last && Date.now() - last > 6 * 3600e3;
  const box = await outbox.all();
  const waiting = box.filter((b) => !sync.settled(b)).length;
  const items = [];
  if (stale) {
    items.push(h('div', { class: 'banner alert' }, icon('alert'),
      h('div', null, h('strong', null, 'Your server has gone quiet'), h('span', null, `It has not answered since ${when(new Date(last).toISOString())}.`))));
  } else if (!online) {
    items.push(h('div', { class: 'banner warn' }, icon('offline'),
      h('div', null, h('strong', null, 'You’re offline'), h('span', null, 'Answers are kept and sent when the server is back.', statusText ? ' (' + statusText + ')' : ''))));
  }
  // Over an Ask, only what bears on answering it.
  const quiet = page === 'ask' && !wide.matches;
  if (push.isLost() && !quiet) {
    const btn = h('button', { class: 'link' }, 'Turn on');
    btn.addEventListener('click', () => busy(btn, push.vapidKey().then(push.enable)
      .then(() => toast('Notifications are on again.'))
      .catch((e) => toast(e.message, 'error'))));
    items.push(h('div', { class: 'banner alert' }, icon('bell'),
      h('div', null, h('strong', null, 'Notifications stopped on this device'), h('span', null, 'New Asks won’t alert you until you turn them back on.')), btn));
  }
  for (const d of ((await kv.get('devices')) || []).filter((x) => x.status === 'pending' && !x.current && !quiet)) {
    if (page !== 'settings') items.push(h('div', { class: 'banner warn' }, icon('device'),
      h('div', null, h('strong', null, `“${d.name}” wants to sign in as you`)), h('a', { class: 'link', href: '#/settings/devices' }, 'Review')));
  }
  if (waiting) items.push(h('div', { class: 'banner' }, icon('send'), h('div', null, h('strong', null, waiting === 1 ? 'Not sent yet' : waiting + ' not sent yet'))));
  for (const f of box.filter((b) => b.state === 'failed')) {
    items.push(h('div', { class: 'banner alert' }, icon('alert'),
      h('div', null, h('strong', null, 'Not sent: “' + f.title + '”'), h('span', null, f.error)),
      h('button', { class: 'link', onclick: () => sync.dismissFailed(f.rid) }, 'Dismiss')));
  }
  for (const c of box.filter((b) => b.state === 'changed' && here() !== '#/ask/' + encodeURIComponent(b.ask))) {
    items.push(h('div', { class: 'banner warn' }, icon('alert'),
      h('div', null, h('strong', null, '“' + c.title + '” changed while you answered'), h('span', null, 'Nothing was sent.')),
      h('a', { class: 'link', href: '#/ask/' + encodeURIComponent(c.ask) }, 'Read it again')));
  }
  if (el) el.replaceChildren(...items);
  const pend = new Set(box.filter((b) => !sync.settled(b)).map((b) => b.ask));
  const open = (await askStore.all()).filter((a) => sync.waits(a) && !pend.has(a.id));
  const root_ = document.documentElement.dataset;
  root_.open = String(open.length);
  root_.wave = open.some((a) => a.urgency === 'critical') ? 'urgent' : open.some((a) => a.urgency !== 'low') ? 'waiting' : open.length ? 'low' : 'flat';
  const badge = document.getElementById('tab-badge');
  if (badge) {
    badge.hidden = !open.length;
    badge.textContent = open.length > 99 ? '99+' : String(open.length);
  }
}

function errorBox(msg, retry) {
  return h('div', { class: 'banner alert' }, icon('alert'), h('div', null, h('span', null, msg)), retry ? h('button', { class: 'link', onclick: retry }, 'Try again') : null);
}

// The moment after an answer: the dot is you, and the wave leaves it again,
// this time towards the agent.
function celebrate(title, sub) {
  const el = h('div', { class: 'celebrate', role: 'status' },
    h('div', { class: 'sent-line' }, h('span', { class: 'sent-wave' }, wave(20)), h('span', { class: 'sent-dot' }, icon('check'))),
    h('div', { class: 'celebrate-title' }, title), sub ? h('div', { class: 'celebrate-sub' }, sub) : null);
  document.body.append(el);
  haptic();
  const ms = matchMedia('(prefers-reduced-motion: reduce)').matches ? 600 : 1050;
  return new Promise((done) => {
    setTimeout(() => { done(); el.classList.add('out'); }, ms);
    setTimeout(() => el.remove(), ms + 320);
  });
}

// ---- Sign in ----

// One tap and Face ID: the passkey says who you are, so nothing is typed. The
// password is for an account's first device, and for one without the passkey.
function signInScreen(error) {
  me = null;
  trail = [];
  current = null;
  page = null;
  Object.assign(older, { asks: [], before: null, all: false });
  const st = push.status();
  // A setup link ends at /app/?address=…: a new account, with no passkey yet.
  const hint = new URLSearchParams(location.search).get('address');
  const address = hint && /^[^\s@]+@[^\s@]+$/.test(hint) ? hint : '';
  const usePasskey = passkey.supported();
  const passkeyFirst = usePasskey && !address;
  const message = h('div', { role: 'alert' }, error ? errorBox(error) : null);

  const pw = h('button', { class: passkeyFirst ? 'link' : 'primary big' }, 'Use password');
  pw.addEventListener('click', () => busy(pw, api.beginSignIn(address).catch((e) => toast(e.message, 'error'))));

  const pk = usePasskey ? h('button', { class: passkeyFirst ? 'primary big' : 'big' }, icon('faceid'), 'Sign in with passkey') : null;
  if (pk) {
    // The challenge is fetched before the tap, so Safari shows the passkey
    // sheet straight from it. It lasts 5 minutes; an older one is replaced.
    let opts = null;
    let asking = null;
    const load = () => api.passkeyOptions().then((o) => { opts = { o, at: Date.now() }; return o; });
    const signIn = async (tapped) => {
      if (asking) asking.abort(); // only one passkey sheet can be open
      const mine = asking = new AbortController();
      try {
        const o = opts && Date.now() - opts.at < 4 * 60e3 ? opts.o : await load();
        opts = null; // a challenge works once
        const signed = await passkey.signIn(o, mine.signal);
        await api.passkeySignIn(signed);
        await start();
      } catch (e) {
        if (asking !== mine) return;
        if (pk.isConnected && e.name !== 'AbortError' && (tapped || e.name !== 'NotAllowedError')) {
          message.replaceChildren(errorBox(e.name === 'NotAllowedError' ? 'No passkey was used. Try again, or use your password.' : e.message));
        }
        load().catch(() => {});
      }
    };
    pk.addEventListener('click', () => { message.replaceChildren(); busy(pk, signIn(true)); });
    // Signed in here before and not signed out by hand: ask at once, no tap.
    const ready = load();
    if (passkeyFirst) {
      Promise.all([kv.get('identity'), ready]).then(([id]) => {
        if (id && !asking && pk.isConnected && document.visibilityState === 'visible') return signIn(false);
      }).catch(() => {});
    } else ready.catch(() => {});
  }

  document.documentElement.dataset.wave = 'waiting';
  mount(root, h('main', { class: 'splash welcome' },
    h('div', { class: 'welcome-top' },
      h('div', { class: 'line', 'aria-hidden': 'true' }, h('div', { class: 'line-wave' }, wave()), h('span', { class: 'you' })),
      h('h1', null, 'Your agents ask.', h('br'), 'You decide.'),
      h('p', { class: 'lead' }, 'Questions and approvals from your agents, answered in a tap.')),
    h('div', { class: 'welcome-bottom' },
      message,
      st.needsInstall ? installHint() : null,
      ...(passkeyFirst ? [pk, pw] : [pw, pk]),
      h('p', { class: 'fine' }, icon('lock'), h('span', null, 'You sign in on your own server, ', h('strong', null, location.host))))));
}

function installHint() {
  return h('section', { class: 'hint install' },
    h('span', { class: 'hint-icon' }, icon('share')),
    h('div', null,
      h('h3', null, 'Add Wavio to your Home Screen'),
      h('p', null, 'Notifications on iPhone and iPad need it (iOS 16.4 or later). Tap Share, then “Add to Home Screen”, and open Wavio from there.')));
}

// ---- Setup: passkey, verification, notifications ----

async function setupScreen() {
  sync.stop();
  current = null;
  page = null;
  const status = me.device.status;
  const body = h('div', { class: 'welcome-bottom' });
  const top = h('div', { class: 'welcome-top' });
  mount(root, h('main', { class: 'splash welcome' }, top, body));

  if (!passkey.supported()) {
    top.append(h('div', { class: 'hero-glyph' }, icon('key')), h('h1', null, 'Passkeys needed'));
    body.append(errorBox('This browser can’t use passkeys, which Wavio needs to keep your approvals safe.'), signOutButton());
    return;
  }

  if (status === 'pending') {
    top.append(
      h('div', { class: 'hero-glyph' }, icon('device')),
      h('h1', null, 'Approve this device'),
      h('p', { class: 'lead' }, 'On a device you already use, open Wavio, go to Settings, then Devices, and approve “', me.device.name, '”. Check that it shows this code.'),
      h('div', { class: 'code' }, shortKey(deviceKeyId(me.device))));
    body.append(
      h('button', { class: 'primary big', onclick: (e) => busy(e.currentTarget, start()) }, 'I’ve approved it'),
      h('p', { class: 'fine' }, h('span', null, 'Or ask your server’s operator to run ', h('code', null, 'hilpd device verify ' + me.device.id))),
      signOutButton());
    return;
  }

  // status "new": no passkey yet. Fetch the options first, so the tap can
  // go straight to the passkey sheet.
  let opts = null;
  const create = h('button', { class: 'primary big', disabled: true }, icon('faceid'), 'Create a passkey');
  const useExisting = h('button', { class: 'big' }, 'I already have a Wavio passkey');
  create.addEventListener('click', () => busy(create, passkey.register(opts, me.device.name).then(() => start()).catch(passkeyError)));
  useExisting.addEventListener('click', () => {
    const p = passkey.sign(passkey.selfVerifyPayload(me.device.id, me.principal.id));
    busy(useExisting, p.then((proof) => api.call('POST', '/device/verify-self', { proof })).then(() => start()).catch(passkeyError));
  });
  top.append(
    h('div', { class: 'hero-glyph' }, icon('faceid')),
    h('h1', null, 'Protect your approvals'),
    h('p', { class: 'lead' }, 'A passkey signs what you approve, using Face ID, Touch ID or your device code. It also signs you in, so you won’t need your password again.'));
  body.append(
    create,
    useExisting,
    h('p', { class: 'fine' }, h('span', null, 'Use your existing passkey if it syncs to this device through iCloud Keychain or Google Password Manager.')),
    signOutButton());
  passkey.registrationOptions().then((o) => {
    opts = o;
    create.disabled = false;
    // The account has a passkey already: using it is one tap, while a new one
    // has to be approved from another device.
    if ((o.excludeCredentials || []).length) {
      create.classList.remove('primary');
      useExisting.classList.add('primary');
      body.insertBefore(useExisting, create);
    }
  })
    .catch((e) => body.prepend(errorBox('Couldn’t start passkey set-up: ' + e.message, () => setupScreen())));
}

// A device's signing key: its passkey's, or a native app's device key.
function deviceKeyId(d) {
  return (d.passkey && d.passkey.key_id) || d.key_id || '';
}

function passkeyError(e) {
  if (e && e.name === 'NotAllowedError') toast('Cancelled.');
  else if (e && e.name === 'InvalidStateError') toast('This device already has a Wavio passkey. Use “I already have a Wavio passkey”.');
  else toast(e.message || String(e), 'error');
}

async function signOut() {
  sync.stop();
  await push.disable().catch(() => {});
  await api.signOut();
  history.replaceState(null, '', '#/'); // the next sign-in starts at the list
  signInScreen();
}

function signOutButton() {
  return h('button', { class: 'link danger', onclick: signOut }, 'Sign out');
}

// ---- Inbox ----

async function pendingByAsk() {
  const m = new Map();
  for (const b of await outbox.all()) if (b.state !== 'changed') m.set(b.ask, { failed: 'Not sent', waiting: 'Not sent yet' }[b.state] || 'Sending…');
  return m;
}

function section(title, items, cls = '') {
  return h('section', { class: 'list ' + cls }, title ? h('h2', { class: 'section' }, title) : null, items);
}

const WORDS = ['No', 'One', 'Two', 'Three', 'Four', 'Five', 'Six', 'Seven', 'Eight', 'Nine', 'Ten'];
const word = (n) => WORDS[n] || String(n);
const things = (n) => word(n) + (n === 1 ? ' thing' : ' things');

// Waiting: what is first in line, large, and the rest under it.
function waitingList(selected) {
  const list = h('div', { class: 'lists' });
  const add = h('button', { type: 'button', class: 'add', 'aria-label': 'New task', hidden: true, onclick: () => task.taskSheet() }, icon('plus'));
  const notify = h('div');
  const refresh = async () => {
    const all = await askStore.all();
    const pend = await pendingByAsk();
    const mine = sortAsks(all.filter((a) => sync.isOpen(a) && !pend.has(a.id)));
    const open = mine.filter(sync.waits);
    const later = mine.filter(sync.isLater).sort((a, b) => new Date(a.deferred_until) - new Date(b.deferred_until));
    await task.load();
    add.hidden = !task.canStart();
    const rows = (l) => l.map((a) => card(a, null, { on: a.id === selected }));
    const now = open.filter((a) => a.urgency !== 'low');
    const low = open.filter((a) => a.urgency === 'low');
    const urgent = now.filter((a) => a.urgency === 'critical').length;
    const rest = open.length - urgent;
    if (!open.length) {
      if (await kv.get('last_sync')) headline('All quiet.', 'Nothing needs you.'); else headline('One moment.', 'Checking with your server…');
    } else if (urgent) headline(things(urgent) + ' can’t wait.', rest ? things(rest) + ' can.' : '', true);
    else if (now.length) headline(things(now.length) + (now.length === 1 ? ' needs you.' : ' need you.'), low.length ? word(low.length) + ' more when you have time.' : '');
    else headline('Nothing pressing.', things(low.length) + ' for when you have time.');
    list.replaceChildren(...[
      now.length ? section(null, [card(now[0], null, { hero: true, on: now[0].id === selected }), ...rows(now.slice(1))]) : null,
      low.length ? section(now.length ? 'When you have time' : null, rows(low)) : null,
      later.length ? section('Later', rows(later)) : null,
    ].filter(Boolean));
  };
  const st = push.status();
  if (st.needsInstall) notify.append(installHint());
  else if (st.supported && st.permission === 'default') notify.append(notifyPrompt(notify));
  const frame = listFrame(notify, list);
  frame.querySelector('.headline').append(add);
  return { frame, refresh };
}

const listPane = (selected) => (lastTab === 'history' ? doneList(selected) : waitingList(selected));

async function listScreen() {
  const l = listPane();
  mount(root, wide.matches
    ? [h('aside', { class: 'side' }, l.frame), h('main', { class: 'pane idle' }, mark(), h('p', null, lastTab === 'history' ? 'Choose one to read it.' : 'Choose one to answer it.'))]
    : h('main', { class: 'tabbed' }, l.frame));
  const refresh = async () => { await l.refresh(); await renderStatus(); };
  current = { refresh };
  return refresh();
}

function notifyPrompt(container) {
  let key = null;
  push.vapidKey().then((k) => { key = k; }).catch(() => {});
  const btn = h('button', { class: 'primary small' }, 'Turn on');
  btn.addEventListener('click', () => busy(btn, (key ? push.enable(key) : push.vapidKey().then(push.enable))
    .then(() => { container.replaceChildren(); toast('Notifications are on.'); rerender(); })
    .catch((e) => toast(e.message, 'error'))));
  return h('section', { class: 'hint' },
    h('span', { class: 'hint-icon' }, icon('bell')),
    h('div', null, h('h3', null, 'Know when you’re needed'), h('p', null, 'Get a notification when an agent is waiting on you.')),
    btn);
}

// ---- One Ask ----

let cameUp = false; // this Ask came up by itself, after another

async function askScreen(id) {
  const holder = h('div', { class: 'ask-holder' });
  const dockSlot = h('div', { class: 'dock-slot' });
  const navTitle = h('span', { class: 'nav-title' });
  const more = h('button', { type: 'button', class: 'more-next', hidden: true });
  const side = wide.matches ? listPane(id) : null;
  const main = h('main', { class: 'pushed' }, side ? null : h('div', { id: 'status' }), holder);
  const list = lastTab === 'history' ? '#/history' : '#/';
  mount(root,
    side ? h('aside', { class: 'side' }, side.frame) : null,
    h('div', { class: 'pane ask-pane' }, navBar(list, lastTab === 'history' ? 'Done' : 'Waiting', navTitle, more), main, dockSlot));

  // The others in line. What can wait until there is time is never pushed on
  // someone who is answering what can't.
  const others = async (low) => {
    const pend = await pendingByAsk();
    return sortAsks((await askStore.all()).filter((a) => a.id !== id && sync.waits(a) && !pend.has(a.id) && !skipped.has(a.id) && (low || a.urgency !== 'low')));
  };
  const advance = (next) => { cameUp = !!next; if (next) swap('#/ask/' + encodeURIComponent(next.id), 'next'); else back(list); };
  // A second tap meant for the last Ask must not answer this one.
  if (cameUp) { dockSlot.inert = true; setTimeout(() => { dockSlot.inert = false; }, 700); }
  cameUp = false;
  let isLow = false;
  more.addEventListener('click', async () => { skipped.add(id); advance((await others(isLow))[0]); });
  let reported = null; // what the server was told was opened
  let form = null; // the last one drawn, with what they typed
  let asked = null; // the question it answers: a follow-up is another one
  let changing = false;
  let drawn = null; // what the screen shows
  const refresh = async () => {
    if (side) await side.refresh();
    let a = await askStore.get(id);
    if (!a) {
      try { a = await api.get('/asks/' + encodeURIComponent(id)); await askStore.putMany([a]); } catch (e) {
        holder.replaceChildren(errorBox('This item isn’t available: ' + e.message));
        return renderStatus();
      }
    }
    isLow = a.urgency === 'low';
    const pend = (await pendingByAsk()).get(id);
    const draft = ((await outbox.all()).find((b) => b.ask === id && b.state === 'changed') || {}).draft;
    const left = sync.isOpen(a) && !pend && lastTab !== 'history' ? (await others(isLow)).length : 0;
    more.hidden = !left;
    more.replaceChildren(left + ' more', icon('chevron'));
    more.setAttribute('aria-label', 'Skip to the next one. ' + left + ' more waiting.');
    await renderStatus();
    const deviceNames = Object.fromEntries(((await kv.get('devices')) || []).map((d) => [d.id, d.name]));
    // Don't redraw under the person's fingers, which loses what they typed:
    // only when something on the screen changed. Being marked as seen, by this
    // very screen, or as shown on a phone, is no change.
    const { version, updated, released_at, shown_at, reminders, log, state, ...shown } = a;
    const key = JSON.stringify(shown) + '|' + (state === 'seen' ? 'delivered' : state) + '|' + (pend || '') + '|' + changing + '|' + !!draft;
    // Opening a critical one is what stops it from coming back every few
    // minutes, each time it starts again: when it asks something more, is
    // raised to critical, or is back after "Later".
    const opened = a.urgency === 'critical' && sync.isOpen(a) ? [a.revision, a.deferred_until].join() : a.state === 'delivered' ? 'new' : null;
    if (opened && opened !== reported) {
      reported = opened;
      api.call('POST', '/asks/' + encodeURIComponent(id) + '/seen').catch(() => { if (reported === opened) reported = null; });
    }
    if (drawn === key) return;
    drawn = key;
    // The agent changed it while they were answering: what they typed and
    // chose goes over to the new one, and so does the box they are typing in.
    // An answer that was just refused because of a change comes back as draft.
    const question = (a.follow_up ? a.follow_up.id : '') + '|' + !!draft;
    const typed = form && sync.isOpen(a) && !pend && question === asked ? form.typed() : null;
    const at = typed && document.activeElement;
    const v = askView(a, {
      principal: me.principal.id,
      pending: pend,
      draft: typed || draft,
      changing,
      onChange: () => { changing = true; refresh(); },
      deviceNames,
      passkeyIds: me.device.passkey && me.device.passkey.credential_id ? [me.device.passkey.credential_id] : [],
      onAnswered: async (r) => {
        const again = changing;
        changing = false;
        if (r.sent === 'changed' || r.sent === 'failed') { await refresh(); main.scrollTo({ top: 0, behavior: 'smooth' }); return; }
        const queue = lastTab === 'history' ? [] : await others(isLow);
        const sub = r.sent === 'waiting' ? 'It goes when your server answers. It counts only if it gets there in time.' : queue.length ? word(queue.length) + ' more' : null;
        const title = r.sent === 'waiting' ? 'Not sent yet' : { approved: 'Approved', answered: r.signed ? 'Signed and sent' : 'Sent', declined: 'Declined', deferred: 'See you later', question: 'Asked ' + r.agent }[r.outcome] || 'Sent';
        await celebrate(title, sub);
        // Straight on to the next, unless they have gone somewhere else meanwhile.
        if (here() === '#/ask/' + encodeURIComponent(id)) if (again) await refresh(); else advance(queue[0]);
      },
    });
    holder.replaceChildren(v.body);
    dockSlot.replaceChildren(...(v.dock ? [v.dock] : []));
    navTitle.textContent = agentName(a);
    form = v;
    asked = question;
    if (at && at.tagName === 'TEXTAREA') {
      const box = [...holder.querySelectorAll('textarea')].find((b) => b.className === at.className && b.value === at.value);
      if (box) setTimeout(() => { box.focus({ preventScroll: true }); box.setSelectionRange(at.selectionStart, at.selectionEnd); });
    }
  };
  // The agent's name appears in the bar once the header scrolls under it.
  main.addEventListener('scroll', () => navTitle.classList.toggle('show', main.scrollTop > 56), { passive: true });
  current = { refresh };
  return refresh();
}

// ---- Done ----

const DONE = new Set(['answered', 'resolved', 'expired', 'withdrawn']);

const older = { asks: [], before: null, all: false }; // loaded past the 7 days the app keeps, until they sign out

function doneList(selected) {
  const list = h('div', { class: 'lists' });
  const moreBtn = h('button', { class: 'link more', hidden: older.all }, 'Load older');
  const refresh = async () => {
    const pend = await pendingByAsk();
    const seen = new Set();
    // Everything that no longer waits for you: what you answered (the agent
    // may not close it until its next run) and what is closed.
    const closed = [...await askStore.all(), ...older.asks].filter((a) => (DONE.has(a.state) || pend.has(a.id)) && !seen.has(a.id) && seen.add(a.id))
      .sort((a, b) => new Date(b.updated) - new Date(a.updated));
    const days = new Map();
    for (const a of closed) {
      const k = dayLabel(a.updated || a.created);
      if (!days.has(k)) days.set(k, []);
      days.get(k).push(a);
    }
    headline('Done.', closed.length ? (older.asks.length || older.all ? 'Everything answered or closed.' : 'What you answered in the last 7 days.') : 'Nothing answered in the last 7 days.');
    list.replaceChildren(...[...days].map(([day, items]) => section(day, items.map((a) => card(a, pend.get(a.id), { on: a.id === selected })))));
  };
  moreBtn.addEventListener('click', () => busy(moreBtn, (async () => {
    const q = new URLSearchParams({ state: 'closed', limit: '50' });
    if (older.before) q.set('before', older.before);
    const r = await api.get('/asks?' + q);
    older.asks.push(...r.asks);
    await askStore.putMany(r.asks);
    older.before = r.before;
    older.all = moreBtn.hidden = !r.before || !r.asks.length;
    await refresh();
  })().catch((e) => toast(e.message, 'error'))));
  return { frame: listFrame(list, moreBtn), refresh };
}

// ---- Settings ----

function group(title, ...body) {
  return h('section', { class: 'settings-group' }, title ? h('h2', { class: 'section' }, h('span', null, title)) : null, h('div', { class: 'group' }, ...body));
}

function cell(text, sub, ...trailing) {
  return h('div', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, text), sub ? h('span', { class: 'desc' }, sub) : null), ...trailing);
}

function link(to, glyph, text, value, warn) {
  return h('a', { class: 'cell', href: '#/settings/' + to }, h('span', { class: 'cell-icon' }, icon(glyph)),
    h('span', { class: 'cell-text' }, h('span', null, text)), h('span', { class: 'value' + (warn ? ' warn' : '') }, value), icon('chevron', 'go-in'));
}

// Settings: a short list that says how things stand, each row a screen.
const SETTINGS = {
  notifications: ['Notifications', (d) => [notificationsSection(), d.settings ? deliveryForm(d.settings) : null]],
  devices: ['Devices', (d) => [devicesSection(d.devices)]],
  agents: ['Agents', (d) => [agentsSection(d.agents)]],
  rules: ['Old standing rules', (d) => [policiesSection(d.policies)]],
  about: ['This device', () => [group(null,
    cell('Device', null, h('span', { class: 'value' }, me.device.name)),
    cell('Passkey', null, h('code', { class: 'value' }, shortKey(deviceKeyId(me.device)))),
    cell('Server', null, h('span', { class: 'value' }, me.server.url.replace(/^https?:\/\//, ''))),
    cell('Protocol', null, h('span', { class: 'value' }, 'HILP ' + me.server.version)))]],
};

function settingsHome({ settings, devices, agents, policies }) {
  const name = me.principal.name || me.principal.id;
  const st = push.status();
  const on = st.permission === 'granted' && !push.isOff() && !push.isLost();
  const quiet = settings && settings.quiet_hours;
  const pending = devices.filter((d) => d.status === 'pending').length;
  return [
    h('section', { class: 'profile' },
      h('span', { class: 'you', 'aria-hidden': 'true' }, h('span', null, initial())),
      h('div', null, h('h1', null, name), h('div', { class: 'profile-sub' }, me.principal.id))),
    on || (st.supported && st.permission === 'denied') || (!st.supported && !st.needsInstall) ? null : notificationsSection(),
    group(null,
      link('notifications', 'bell', 'Notifications', !on ? 'Off' : quiet ? 'Quiet ' + quiet.start + ' to ' + quiet.end : 'On'),
      link('devices', 'device', 'Devices', pending ? pending + ' to approve' : String(devices.filter((d) => d.status !== 'revoked').length), !!pending),
      link('agents', 'agent', 'Agents', String(agents.length)),
      policies.length ? link('rules', 'rule', 'Old standing rules', String(policies.length)) : null,
      link('about', 'lock', 'This device', '')),
    h('section', { class: 'settings-group' }, h('div', { class: 'group' },
      h('button', { class: 'cell action danger', onclick: () => sheet('Sign out of Wavio?', (close) => [
        h('p', { class: 'sheet-text' }, 'This device stops receiving notifications. Answers not yet sent stay on it until you sign in again.'),
        h('button', { class: 'danger big', onclick: () => { close(); signOut(); } }, 'Sign out'),
        h('button', { class: 'big', onclick: close }, 'Cancel')]) }, 'Sign out')))];
}

function settingsScreen(which) {
  const sub = SETTINGS[which];
  const body = h('div', { class: 'settings' });
  mount(root, h('div', { class: 'pane whole' },
    navBar(sub ? '#/settings' : lastTab === 'history' ? '#/history' : '#/', sub ? 'Settings' : lastTab === 'history' ? 'Done' : 'Waiting', h('span', { class: 'nav-title' + (sub ? '' : ' show') }, sub ? sub[0] : 'Settings')),
    h('main', { class: 'pushed' }, h('div', { id: 'status' }), sub ? h('h1', { class: 'page-title' }, sub[0]) : null, body)));
  let shown = null;
  const refresh = async () => {
    const [settings, devices, agents, policies] = await Promise.all(['settings', 'devices', 'agents', 'policies'].map((k) => kv.get(k)));
    const d = { settings, devices: devices || [], agents: agents || [], policies: policies || [] };
    // Drawn again only when something changed, and never under a field in use.
    const key = JSON.stringify([d, push.status(), push.isOff(), push.isLost()]);
    if (key !== shown && !body.querySelector('.delivery :focus')) {
      shown = key;
      body.replaceChildren();
      mount(body, sub ? sub[1](d) : settingsHome(d));
    }
    await renderStatus();
  };
  current = { refresh };
  return refresh();
}

// A choice of numbers, in words; a value set elsewhere is kept and shown.
function pick(label, value, choices, unit) {
  const all = choices.some(([v]) => v === value) || value == null ? choices : [[value, value + ' ' + unit], ...choices];
  return h('select', { 'aria-label': label }, all.map(([v, l]) => h('option', { value: String(v), selected: v === value }, l)));
}

function zones(current) {
  let all = [];
  try { all = Intl.supportedValuesOf('timeZone'); } catch { /* an older browser: only what is set */ }
  const mine = Intl.DateTimeFormat().resolvedOptions().timeZone;
  return [...new Set([current, mine, ...all].filter(Boolean))];
}

// Every change saves itself, as in the phone's own Settings.
function deliveryForm(s) {
  const tz = h('select', { 'aria-label': 'Time zone' }, zones(s.timezone).map((z) => h('option', { value: z, selected: z === s.timezone }, z.replace(/_/g, ' '))));
  const quiet = toggle({ checked: !!s.quiet_hours, 'aria-label': 'Quiet hours' });
  const qs = h('input', { type: 'time', required: true, value: s.quiet_hours ? s.quiet_hours.start : '23:00', 'aria-label': 'Quiet hours start' });
  const qe = h('input', { type: 'time', required: true, value: s.quiet_hours ? s.quiet_hours.end : '07:00', 'aria-label': 'Quiet hours end' });
  const rem = pick('Remind me', s.reminder_hours, [[1, 'Every hour'], [3, 'Every 3 hours'], [6, 'Every 6 hours'], [12, 'Every 12 hours'], [24, 'Every day'], [48, 'Every 2 days'], [168, 'Every week']], 'hours');
  const lock = h('select', { 'aria-label': 'Lock screen shows' }, h('option', { value: 'generic', selected: s.lock_screen === 'generic' }, 'Nothing'), h('option', { value: 'title', selected: s.lock_screen === 'title' }, 'Who and what'));
  const row = (text, sub, control, hidden) => h('label', { class: 'cell', hidden }, h('span', { class: 'cell-text' }, h('span', null, text), sub ? h('span', { class: 'desc' }, sub) : null), control);
  const from = row('From', null, qs);
  const to = row('To', null, qe);
  const paintQuiet = () => { from.hidden = to.hidden = !quiet.checked; };
  paintQuiet();
  const form = h('form', { class: 'delivery', onsubmit: (e) => e.preventDefault() },
    group('Quiet hours',
      row('Quiet hours', 'Hold notifications while you rest. Which agents may still interrupt is under Agents.', quiet),
      from, to,
      row('Time zone', null, tz)),
    group('Reminders',
      row('Remind me', null, rem)),
    group('Privacy',
      row('Lock screen shows', 'Never payments or private facts', lock)));
  let saving = Promise.resolve();
  form.addEventListener('change', () => {
    paintQuiet();
    if (!form.checkValidity()) return;
    const v = {
      timezone: tz.value,
      quiet_hours: quiet.checked ? { start: qs.value, end: qe.value } : null,
      reminder_hours: Number(rem.value),
      lock_screen: lock.value,
    };
    // One at a time and in order, so the last change is the one that stays.
    saving = saving.then(() => api.call('PUT', '/settings', v)).then(async (r) => {
      Object.assign(s, r.data || v);
      await kv.set('settings', { ...s });
    }).catch((err) => toast('Not saved: ' + err.message, 'error'));
  });
  return form;
}

function removeDevice(d) {
  sheet('Remove “' + d.name + '”?', (close) => [
    h('p', { class: 'sheet-text' }, 'It is signed out and can no longer answer for you.'),
    h('button', { class: 'danger big', dataset: { sheetPrimary: '' }, onclick: (e) => busy(e.currentTarget, api.call('DELETE', '/devices/' + encodeURIComponent(d.id)).then(() => { close(); sync.restart(); }).catch((err) => toast(err.message, 'error'))) }, 'Remove device'),
    h('button', { class: 'big', onclick: close }, 'Cancel')]);
}

function devicesSection(devices) {
  return group(null, devices.filter((d) => d.status !== 'revoked').map((d) => h('div', { class: 'cell' },
    h('span', { class: 'cell-icon' + (d.status === 'pending' ? ' warn' : '') }, icon('device')),
    h('span', { class: 'cell-text' },
      h('span', null, d.name, d.current ? h('span', { class: 'tag' }, 'This device') : null),
      h('span', { class: 'desc' }, d.status === 'pending' ? 'Waiting for your approval' : [d.status === 'verified' ? null : d.status, d.client_name, d.last_seen ? 'seen ' + relative(d.last_seen) : null, d.last_shown ? 'last notification ' + relative(d.last_shown) : null].filter(Boolean).join(' · '))),
    d.status === 'pending' ? h('button', { class: 'primary small', onclick: () => verifyDevice(d) }, 'Approve')
      : d.current ? null : h('button', { class: 'link danger', 'aria-label': 'Remove ' + d.name, onclick: () => removeDevice(d) }, 'Remove'))));
}

// The person compares the code the new device shows with this one first.
// The sign button is tapped directly, so Safari allows the passkey prompt.
function verifyDevice(d) {
  sheet('Approve “' + d.name + '”?', (close) => [
    h('p', { class: 'sheet-text' }, 'Only approve it if that device shows this same code.'),
    h('div', { class: 'code' }, shortKey(deviceKeyId(d))),
    h('button', { class: 'primary big', dataset: { sheetPrimary: '' }, onclick: (e) => {
      const p = passkey.sign(passkey.verifyPayload(d.id, deviceKeyId(d), me.principal.id), me.device.passkey ? [me.device.passkey.credential_id] : []);
      busy(e.currentTarget, p.then((proof) => api.call('POST', '/devices/' + encodeURIComponent(d.id) + '/verify', { proof }))
        .then(() => { close(); toast('Approved.'); sync.restart(); })
        .catch(passkeyError));
    } }, icon('key'), 'The codes match, approve'),
    h('button', { class: 'link danger', onclick: () => { close(); removeDevice(d); } }, 'It isn’t mine, remove it')]);
}

function agentsSection(agents) {
  if (!agents.length) return group(null, h('div', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', { class: 'desc' }, 'No agents yet. Your server’s operator adds them (hilpd agent add).'))));
  const name = (a) => a.name || a.id;
  const change = (a, box, field) => api.call('PATCH', '/agents/' + encodeURIComponent(a.id), { [field]: box.checked })
    .then(() => { a[field] = box.checked; sync.restart(); }).catch((e) => { box.checked = !box.checked; toast(e.message, 'error'); });
  const open = (a) => sheet(name(a), () => {
    const row = (text, sub, field) => {
      const box = toggle({ checked: a[field], 'aria-label': text });
      box.addEventListener('change', () => change(a, box, field));
      return h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, text), h('span', { class: 'desc' }, sub)), box);
    };
    return [h('p', { class: 'sheet-text' }, a.id, a.last_seen ? h('span', { class: 'desc' }, 'Last seen ' + relative(a.last_seen)) : null),
      h('div', { class: 'group' },
        row('Can ask you', 'Off: its questions no longer reach you', 'allowed'),
        row('Can interrupt', 'Its urgent alerts come through quiet hours', 'may_interrupt'))];
  });
  return group(null, agents.map((a) => h('button', { type: 'button', class: 'cell row', onclick: () => open(a) },
    face({ agent_info: a }),
    h('span', { class: 'cell-text' }, h('span', null, name(a)),
      h('span', { class: 'desc' }, a.enabled === false ? 'Disabled by the operator' : !a.allowed ? 'Can’t ask you' : [a.last_seen ? 'Seen ' + relative(a.last_seen) : 'Not seen yet', a.may_interrupt ? 'can interrupt' : null].filter(Boolean).join(' · '))),
    icon('chevron', 'go-in'))));
}

// Rules kept by the server for agents still on 2027-01. An agent that moves to
// 2.0 is handed its own, writes them down and tells you.
function policiesSection(policies) {
  return group(null, policies.map((p) => h('div', { class: 'cell' },
    h('span', { class: 'cell-text' }, h('span', null, p.text), h('span', { class: 'desc' }, [p.agent, p.topic, when(p.created)].filter(Boolean).join(' · '))),
    h('button', { class: 'link danger', onclick: (e) => busy(e.currentTarget, api.call('DELETE', '/policies/' + encodeURIComponent(p.id)).then(() => sync.restart()).catch((err) => toast(err.message, 'error'))) }, 'Revoke'))));
}

function notificationsSection() {
  const st = push.status();
  if (st.needsInstall) return h('section', { class: 'settings-group' }, installHint());
  let row;
  if (!st.supported) row = cell('Notifications', 'This browser can’t receive them');
  else if (st.permission === 'granted' && !push.isOff() && !push.isLost()) {
    row = cell('Notifications', 'On for this device', h('button', { class: 'link', onclick: (e) => busy(e.currentTarget, push.disable().then(() => { toast('Notifications are off for this device.'); rerender(); })) }, 'Turn off'));
  } else if (st.permission === 'denied') row = cell('Notifications', 'Blocked. Allow them for Wavio in your device’s settings.');
  else {
    const holder = h('div');
    holder.append(notifyPrompt(holder));
    return h('section', { class: 'settings-group' }, holder);
  }
  row.prepend(h('span', { class: 'cell-icon' }, icon('bell')));
  return h('section', { class: 'settings-group' }, h('div', { class: 'group' }, row),
    h('p', { class: 'footnote' }, 'Wavio checks your server whenever it is open. A closed web app can’t check in the background, so a silent server shows as a warning when you next open it.'));
}

boot();
