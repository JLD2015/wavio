// The HILP web app: screens and routing.
import { h, mount, toast, when, relative, busy, shortKey, sheet, toggle, plural, dayLabel, haptic } from './ui.js';
import { icon, mark } from './icons.js';
import { kv, asks as askStore, outbox } from './db.js';
import * as api from './api.js';
import * as sync from './sync.js';
import * as passkey from './passkey.js';
import * as push from './push.js';
import { card, view as askView, sortAsks } from './ask.js';
import * as whatsNew from './whats-new.js';

const root = document.getElementById('app');
const BASE = new URL('../', import.meta.url).pathname;
let me = null;

// ---- Boot ----

async function boot() {
  if ('serviceWorker' in navigator) navigator.serviceWorker.register(BASE + 'sw.js', { scope: BASE }).catch(() => {});
  navigator.serviceWorker?.addEventListener('message', (e) => {
    if (e.data && e.data.type === 'push') sync.restart();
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
  if (document.visibilityState === 'visible') { sync.start(); rerender(); whatsNew.check(); } else sync.stop();
});
window.addEventListener('hashchange', () => route());

// iOS only shows :active styles when a touch listener exists.
document.addEventListener('touchstart', () => {}, { passive: true });

// Lift the dock and sheets above the on-screen keyboard, and get the tab
// bar out of its way.
if (window.visualViewport) {
  const vv = window.visualViewport;
  const lift = () => {
    const kb = Math.max(0, window.innerHeight - vv.height - vv.offsetTop);
    document.documentElement.style.setProperty('--kb', kb + 'px');
    document.documentElement.classList.toggle('kb-open', kb > 80);
  };
  vv.addEventListener('resize', lift);
  vv.addEventListener('scroll', lift);
}

let online = true;
let statusText = '';
let current = null;
let page = null;        // the screen on show: '', 'history', 'settings' or 'ask'
let lastTab = '';       // the tab an Ask was opened from
let animate = null;     // how the next route change moves: 'push', 'pop' or 'tab'
let depth = 0;          // in-app navigations on the history stack
const scrolls = {};     // where each tab was scrolled to

function rerender() {
  if (current && current.refresh) current.refresh();
}

// In-app taps move like a native app: a card pushes its Ask in from the
// right, back pops it, tabs cross-fade. System gestures (the iOS edge swipe)
// already animate, so anything not started by a tap here just swaps.
document.addEventListener('click', (e) => {
  const a = e.target.closest && e.target.closest('a[href^="#/"]');
  if (!a || e.defaultPrevented) return;
  const to = a.getAttribute('href').split('/')[1] || '';
  if (a.classList.contains('back')) {
    animate = 'pop';
    if (depth > 0) { e.preventDefault(); history.back(); }
    return;
  }
  animate = to === 'ask' ? 'push' : 'tab';
});

function route() {
  if (!me || me.device.status !== 'verified') return;
  const hash = location.hash.replace(/^#/, '') || '/';
  const [, p, arg] = hash.split('/');
  const next = p === 'ask' && arg ? 'ask' : ['history', 'settings'].includes(p) ? p : '';
  const how = animate;
  animate = null;
  if (page !== null && page !== 'ask') scrolls[page] = window.scrollY;
  if (next === 'ask' && page !== 'ask' && page !== null) { lastTab = page; depth++; } else if (page === 'ask' && next !== 'ask') depth = Math.max(0, depth - 1);
  document.querySelectorAll('.sheet-wrap').forEach((s) => s.remove());

  const draw = async () => {
    page = next;
    if (next === 'ask') await askScreen(decodeURIComponent(arg));
    else if (next === 'history') await historyScreen();
    else if (next === 'settings') await settingsScreen();
    else await inboxScreen();
    window.scrollTo(0, next === 'ask' ? 0 : scrolls[next] || 0);
  };
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  if (how && document.startViewTransition && !reduce) {
    document.documentElement.dataset.nav = how;
    const t = document.startViewTransition(draw);
    t.finished.finally(() => { delete document.documentElement.dataset.nav; });
  } else draw();
}

// ---- Layout ----

// A centred, chrome-free screen: sign-in, set-up, loading.
function splash(text, ...body) {
  return h('main', { class: 'splash' },
    h('div', { class: 'splash-mark' }, mark('open')),
    text ? h('p', { class: 'splash-text' }, text) : null,
    ...body);
}

// A tab screen: a large title that scrolls with the page, over the tab bar.
function shell(title, eyebrow, ...body) {
  const tab = (href, name, glyph, id) => h('a', { href, class: page === id ? 'on' : '', 'aria-current': page === id ? 'page' : null },
    h('span', { class: 'tab-icon' }, icon(glyph), id === '' ? h('span', { class: 'tab-badge', id: 'tab-badge', hidden: true }) : null),
    h('span', null, name));
  return [
    h('div', { class: 'statusbar-veil', 'aria-hidden': 'true' }),
    h('main', { class: 'tabbed' },
      h('header', { class: 'large' },
        h('div', { class: 'eyebrow-date', id: 'eyebrow' }, eyebrow || ''),
        h('h1', { id: 'title' }, title)),
      h('div', { id: 'status' }),
      ...body),
    h('nav', { class: 'tabs', 'aria-label': 'Sections' },
      tab('#/', 'Inbox', 'inbox', ''),
      tab('#/history', 'History', 'clock', 'history'),
      tab('#/settings', 'Settings', 'sliders', 'settings')),
  ];
}

async function renderStatus() {
  const el = document.getElementById('status');
  if (!el) return;
  const last = await kv.get('last_sync');
  const settings = (await kv.get('settings')) || {};
  const hours = settings.offline_alert_hours || 6;
  const stale = last && Date.now() - last > hours * 3600e3;
  const box = await outbox.all();
  const waiting = box.filter((b) => b.state !== 'failed').length;
  const items = [];
  if (stale) {
    items.push(h('div', { class: 'banner alert' }, icon('alert'),
      h('div', null, h('strong', null, 'Your server has gone quiet'), h('span', null, `It has not answered since ${when(new Date(last).toISOString())}.`))));
  } else if (!online) {
    items.push(h('div', { class: 'banner warn' }, icon('offline'),
      h('div', null, h('strong', null, 'You’re offline'), h('span', null, 'Answers are kept and sent when the server is back.', statusText ? ' (' + statusText + ')' : ''))));
  }
  if (push.isLost()) {
    const btn = h('button', { class: 'link' }, 'Turn on');
    btn.addEventListener('click', () => busy(btn, push.vapidKey().then(push.enable)
      .then(() => toast('Notifications are on again.'))
      .catch((e) => toast(e.message, 'error'))));
    items.push(h('div', { class: 'banner alert' }, icon('bell'),
      h('div', null, h('strong', null, 'Notifications stopped on this device'), h('span', null, 'New Asks won’t alert you until you turn them back on.')), btn));
  }
  if (waiting) items.push(h('div', { class: 'banner' }, icon('send'), h('div', null, h('strong', null, `${waiting} ${plural(waiting, 'answer')} waiting to be sent`))));
  for (const f of box.filter((b) => b.state === 'failed')) {
    items.push(h('div', { class: 'banner alert' }, icon('alert'),
      h('div', null, h('strong', null, 'Not sent: “' + f.title + '”'), h('span', null, f.error)),
      h('button', { class: 'link', onclick: () => sync.dismissFailed(f.rid) }, 'Dismiss')));
  }
  el.replaceChildren(...items);
  const badge = document.getElementById('tab-badge');
  if (badge) {
    const n = (await askStore.all()).filter((a) => sync.isOpen(a)).length - waiting;
    badge.hidden = n <= 0;
    badge.textContent = n > 99 ? '99+' : String(Math.max(0, n));
  }
}

function errorBox(msg, retry) {
  return h('div', { class: 'banner alert' }, icon('alert'), h('div', null, h('span', null, msg)), retry ? h('button', { class: 'link', onclick: retry }, 'Try again') : null);
}

// The moment after an answer: the loop closes, then the inbox returns.
function celebrate(title, sub) {
  const el = h('div', { class: 'celebrate', role: 'status' }, mark('closed', 'draw'), h('div', { class: 'celebrate-title' }, title), sub ? h('div', { class: 'celebrate-sub' }, sub) : null);
  document.body.append(el);
  haptic();
  const reduce = matchMedia('(prefers-reduced-motion: reduce)').matches;
  return new Promise((done) => {
    setTimeout(done, reduce ? 500 : 1100);
    setTimeout(() => el.classList.add('out'), reduce ? 500 : 1100);
    setTimeout(() => el.remove(), reduce ? 700 : 1450);
  });
}

// ---- Sign in ----

// One tap and Face ID: the passkey says who you are, so nothing is typed. The
// password is for an account's first device, and for one without the passkey.
function signInScreen(error) {
  me = null;
  current = null;
  page = null;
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

  mount(root, h('main', { class: 'splash welcome' },
    h('div', { class: 'welcome-top' },
      h('div', { class: 'app-icon', 'aria-hidden': 'true' }, mark('open')),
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
    h('p', { class: 'lead' }, 'A passkey signs approvals that move money or can’t be undone, using Face ID, Touch ID or your device code. It also signs you in, so you won’t need your password again.'));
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
  signInScreen();
}

function signOutButton() {
  return h('button', { class: 'link danger', onclick: signOut }, 'Sign out');
}

// ---- Inbox ----

async function pendingByAsk() {
  const m = new Map();
  for (const b of await outbox.all()) m.set(b.ask, b.state === 'failed' ? 'Not sent' : 'Sending…');
  return m;
}

function section(title, count, items, cls = '') {
  return h('section', { class: 'list ' + cls },
    h('h2', { class: 'section' }, h('span', null, title), count ? h('span', { class: 'count' }, String(count)) : null),
    items);
}

function inboxScreen() {
  const list = h('div', { class: 'lists' });
  const notify = h('div');
  const today = new Date().toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' });
  mount(root, shell('Inbox', today, notify, list));
  const refresh = async () => {
    const all = await askStore.all();
    const pend = await pendingByAsk();
    const open = sortAsks(all.filter((a) => sync.isOpen(a) && !pend.has(a.id)));
    const waiting = all.filter((a) => a.state === 'answered' || pend.has(a.id))
      .sort((a, b) => new Date(b.updated) - new Date(a.updated));
    const last = await kv.get('last_sync');
    const items = [];
    const cards = (l) => l.map((a) => card(a, pend.get(a.id)));
    if (!open.length) {
      items.push(last
        ? h('div', { class: 'empty' }, mark('closed'), h('h2', null, 'All clear'), h('p', null, 'Nothing is waiting for you.'))
        : h('div', { class: 'empty loading' }, mark('busy', 'spin'), h('p', null, 'Checking with your server…')));
    } else {
      const now = open.filter((a) => a.urgency === 'critical');
      const normal = open.filter((a) => a.urgency !== 'critical' && a.urgency !== 'low');
      const low = open.filter((a) => a.urgency === 'low');
      if (now.length) items.push(section('Needs you now', now.length, cards(now), 'urgent'));
      if (normal.length) items.push(section('Waiting for you', normal.length, cards(normal)));
      if (low.length) items.push(section('When you have time', low.length, cards(low)));
    }
    if (waiting.length) items.push(section('Answered', 0, cards(waiting.slice(0, 20)), 'answered'));
    list.dataset.open = String(open.length);
    list.replaceChildren(...items);
    const title = document.getElementById('title');
    if (title && page === '') title.textContent = 'Inbox';
    await renderStatus();
  };
  const st = push.status();
  if (st.needsInstall) notify.append(installHint());
  else if (st.supported && st.permission === 'default') notify.append(notifyPrompt(notify));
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

async function askScreen(id) {
  const holder = h('div', { class: 'ask-holder' });
  const dockSlot = h('div', { class: 'dock-slot' });
  const navTitle = h('span', { class: 'nav-title' });
  const main = h('main', { class: 'pushed' }, h('div', { id: 'status' }), holder);
  const from = lastTab === 'history' ? 'History' : 'Inbox';
  mount(root,
    h('header', { class: 'nav' },
      h('a', { class: 'back', href: lastTab === 'history' ? '#/history' : '#/', 'aria-label': 'Back to ' + from }, icon('back'), h('span', null, from)),
      navTitle),
    main, dockSlot);
  // The page ends where the dock begins, however tall the dock is.
  const fit = () => { const d = dockSlot.firstElementChild; main.style.paddingBottom = ((d ? d.offsetHeight : 0) + 28) + 'px'; };
  const ro = window.ResizeObserver ? new ResizeObserver(fit) : null;
  let seenSent = false;
  const refresh = async () => {
    let a = await askStore.get(id);
    if (!a) {
      try { a = await api.get('/asks/' + encodeURIComponent(id)); await askStore.putMany([a]); } catch (e) {
        holder.replaceChildren(errorBox('This item isn’t available: ' + e.message));
        return;
      }
    }
    const pend = (await pendingByAsk()).get(id);
    const deviceNames = Object.fromEntries(((await kv.get('devices')) || []).map((d) => [d.id, d.name]));
    // Don't redraw under the person's fingers: only when the Ask changed.
    const key = a.version + '|' + a.state + '|' + (pend || '');
    if (holder.dataset.v === key) return;
    holder.dataset.v = key;
    const v = askView(a, {
      principal: me.principal.id,
      pending: pend,
      deviceNames,
      passkeyIds: me.device.passkey && me.device.passkey.credential_id ? [me.device.passkey.credential_id] : [],
      onAnswered: async (r) => {
        const sub = navigator.onLine ? null : 'It will be sent when you’re back online.';
        const title = { answered: r.signed ? 'Signed and sent' : 'Sent', declined: 'Declined', deferred: 'See you later', question: 'Asked ' + r.agent }[r.outcome] || 'Sent';
        await celebrate(title, sub);
        animate = 'pop';
        if (depth > 0) history.back(); else location.hash = lastTab === 'history' ? '#/history' : '#/';
      },
    });
    holder.replaceChildren(v.body);
    dockSlot.replaceChildren(...(v.dock ? [v.dock] : []));
    if (ro) { ro.disconnect(); if (v.dock) ro.observe(v.dock); }
    fit();
    navTitle.textContent = (a.agent_info && a.agent_info.name) || '';
    if (!seenSent && a.state === 'delivered') {
      seenSent = true;
      api.call('POST', '/asks/' + encodeURIComponent(id) + '/seen').catch(() => {});
    }
    await renderStatus();
  };
  // The agent's name appears in the bar once the header scrolls under it.
  const onScroll = () => { if (!navTitle.isConnected) return window.removeEventListener('scroll', onScroll); navTitle.classList.toggle('show', window.scrollY > 56); };
  window.addEventListener('scroll', onScroll, { passive: true });
  current = { refresh };
  return refresh();
}

// ---- History ----

const DONE = new Set(['answered', 'resolved', 'expired', 'withdrawn']);

function historyScreen() {
  const list = h('div', { class: 'lists' });
  const moreBtn = h('button', { class: 'link more' }, 'Load older');
  let before = null;
  mount(root, shell('History', 'Answered or closed in the last 7 days', list, moreBtn));
  const extra = [];
  const refresh = async () => {
    const all = await askStore.all();
    const seen = new Set();
    // Everything that no longer waits for you: what you answered (the agent
    // may not close it until its next run) and what is closed.
    const closed = [...all, ...extra].filter((a) => DONE.has(a.state) && !seen.has(a.id) && seen.add(a.id))
      .sort((a, b) => new Date(b.updated) - new Date(a.updated));
    const days = new Map();
    for (const a of closed) {
      const k = dayLabel(a.updated || a.created);
      if (!days.has(k)) days.set(k, []);
      days.get(k).push(a);
    }
    list.replaceChildren(...(closed.length
      ? [...days].map(([day, items]) => section(day, 0, items.map((a) => card(a)), 'answered'))
      : [h('div', { class: 'empty' }, h('span', { class: 'empty-glyph' }, icon('clock')), h('h2', null, 'Nothing yet'), h('p', null, 'Nothing answered or closed in the last 7 days.'))]));
    await renderStatus();
  };
  moreBtn.addEventListener('click', () => busy(moreBtn, (async () => {
    const q = new URLSearchParams({ state: 'closed', limit: '50' });
    if (before) q.set('before', before);
    const r = await api.get('/asks?' + q);
    extra.push(...r.asks);
    await askStore.putMany(r.asks);
    before = r.before;
    if (!before || !r.asks.length) moreBtn.hidden = true;
    const eyebrow = document.getElementById('eyebrow');
    if (eyebrow) eyebrow.textContent = 'Everything closed';
    refresh();
  })().catch((e) => toast(e.message, 'error'))));
  current = { refresh };
  return refresh();
}

// ---- Settings ----

function group(title, ...body) {
  return h('section', { class: 'settings-group' }, title ? h('h2', { class: 'section' }, h('span', null, title)) : null, h('div', { class: 'group' }, ...body));
}

function cell(text, sub, ...trailing) {
  return h('div', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, text), sub ? h('span', { class: 'desc' }, sub) : null), ...trailing);
}

function settingsScreen() {
  const body = h('div', { class: 'settings' });
  mount(root, shell('Settings', '', body));
  let editing = false;
  const refresh = async () => {
    if (editing) return;
    const settings = await kv.get('settings');
    const devices = (await kv.get('devices')) || [];
    const agents = (await kv.get('agents')) || [];
    const policies = (await kv.get('policies')) || [];
    const name = me.principal.name || me.principal.id;
    body.replaceChildren(
      h('section', { class: 'profile' },
        h('span', { class: 'avatar me', 'aria-hidden': 'true' }, name.trim().charAt(0).toUpperCase()),
        h('div', null, h('div', { class: 'profile-name' }, name), h('div', { class: 'profile-sub' }, me.principal.id))),
      notificationsSection(),
      settings ? deliveryForm(settings, (v) => { editing = v; }) : null,
      devicesSection(devices),
      agentsSection(agents),
      policiesSection(policies),
      group('This device',
        cell('Device', null, h('span', { class: 'value' }, me.device.name)),
        cell('Passkey', null, h('code', { class: 'value' }, shortKey(deviceKeyId(me.device)))),
        cell('Server', null, h('span', { class: 'value' }, me.server.url.replace(/^https?:\/\//, ''))),
        cell('Protocol', null, h('span', { class: 'value' }, 'HILP ' + me.server.version))),
      h('section', { class: 'settings-group' }, h('div', { class: 'group' },
        h('button', { class: 'cell action danger', onclick: () => sheet('Sign out of Wavio?', (close) => [
          h('p', { class: 'sheet-text' }, 'This device stops receiving notifications. Answers not yet sent stay on it until you sign in again.'),
          h('button', { class: 'danger big', onclick: () => { close(); signOut(); } }, 'Sign out'),
          h('button', { class: 'big', onclick: close }, 'Cancel')]) }, 'Sign out'))));
    await renderStatus();
  };
  current = { refresh };
  return refresh();
}

function deliveryForm(s, setEditing) {
  const tz = h('input', { value: s.timezone || '', 'aria-label': 'Time zone', autocapitalize: 'off', spellcheck: false });
  const quiet = toggle({ checked: !!s.quiet_hours, 'aria-label': 'Quiet hours' });
  const qs = h('input', { type: 'time', value: s.quiet_hours ? s.quiet_hours.start : '23:00', 'aria-label': 'Quiet hours start' });
  const qe = h('input', { type: 'time', value: s.quiet_hours ? s.quiet_hours.end : '07:00', 'aria-label': 'Quiet hours end' });
  const bt = ['critical', 'normal', 'low'].map((u) => [u, h('input', { type: 'checkbox', checked: (s.breakthrough || []).includes(u) })]);
  const num = (v, min, max, label) => h('input', { type: 'number', inputmode: 'numeric', min, max, value: v ?? '', 'aria-label': label });
  const rem = num(s.reminder_hours, 1, 720, 'Remind me every, in hours');
  const esc = num(s.escalate_after, 0, 100, 'Reminders before low becomes normal');
  const off = num(s.offline_alert_hours, 1, 168, 'Hours of server silence before a warning');
  const lock = h('select', { 'aria-label': 'Lock screen shows' }, h('option', { value: 'generic', selected: s.lock_screen === 'generic' }, 'Hide everything'), h('option', { value: 'title', selected: s.lock_screen === 'title' }, 'Show who and what'));
  const save = h('button', { class: 'primary big', type: 'submit' }, 'Save changes');
  const bar = h('div', { class: 'savebar', hidden: true }, save);
  const from = h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'From')), qs);
  const to = h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'To')), qe);
  const breaks = h('div', { class: 'cell stack' }, h('span', { class: 'cell-text' }, h('span', null, 'May break through'), h('span', { class: 'desc' }, 'These still reach you in quiet hours')),
    h('div', { class: 'chips' }, bt.map(([u, cb]) => h('label', { class: 'chip u-' + u }, cb, h('span', null, u.charAt(0).toUpperCase() + u.slice(1))))));
  const paintQuiet = () => { from.hidden = to.hidden = breaks.hidden = !quiet.checked; };
  quiet.addEventListener('change', paintQuiet);
  paintQuiet();
  const form = h('form', { class: 'delivery', novalidate: false },
    group('Quiet hours',
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Quiet hours'), h('span', { class: 'desc' }, 'Hold notifications while you rest')), quiet),
      from, to, breaks,
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Time zone')), tz)),
    group('Reminders',
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Remind me every'), h('span', { class: 'desc' }, 'Hours between reminders')), rem),
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Raise low to normal'), h('span', { class: 'desc' }, 'After this many reminders')), esc)),
    group('Privacy and safety',
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Lock screen'), h('span', { class: 'desc' }, 'Payments and private facts stay hidden')), lock),
      h('label', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', null, 'Warn if the server is silent'), h('span', { class: 'desc' }, 'Hours without an answer from it')), off)),
    bar);
  const dirty = () => { bar.hidden = false; setEditing(true); };
  form.addEventListener('input', dirty);
  form.addEventListener('change', dirty);
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    const v = {
      ...s,
      timezone: tz.value.trim(),
      quiet_hours: quiet.checked ? { start: qs.value, end: qe.value } : null,
      breakthrough: bt.filter(([, cb]) => cb.checked).map(([u]) => u),
      reminder_hours: rem.valueAsNumber,
      escalate_after: esc.valueAsNumber,
      lock_screen: lock.value,
      offline_alert_hours: off.valueAsNumber,
    };
    busy(save, api.call('PUT', '/settings', v).then(async (r) => {
      await kv.set('settings', r.data || v);
      Object.assign(s, r.data || v);
      bar.hidden = true;
      setEditing(false);
      toast('Saved.');
    }).catch((err) => toast(err.message, 'error')));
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
  return group('Devices', devices.filter((d) => d.status !== 'revoked').map((d) => h('div', { class: 'cell' },
    h('span', { class: 'cell-icon' + (d.status === 'pending' ? ' warn' : '') }, icon('device')),
    h('span', { class: 'cell-text' },
      h('span', null, d.name, d.current ? h('span', { class: 'tag' }, 'This device') : null),
      h('span', { class: 'desc' }, d.status === 'pending' ? 'Waiting for your approval' : [d.status === 'verified' ? null : d.status, d.client_name, d.last_seen ? 'seen ' + relative(d.last_seen) : null].filter(Boolean).join(' · '))),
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
  if (!agents.length) return group('Agents', h('div', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', { class: 'desc' }, 'No agents yet. Your server’s operator adds them (hilpd agent add).'))));
  return group('Agents', agents.map((a) => {
    const allowed = toggle({ checked: a.allowed, 'aria-label': 'Allow ' + (a.agent.name || a.agent.id) });
    allowed.addEventListener('change', () => api.call('PATCH', '/agents/' + encodeURIComponent(a.agent.id), { allowed: allowed.checked })
      .then(() => sync.restart()).catch((e) => { allowed.checked = !allowed.checked; toast(e.message, 'error'); }));
    return [
      h('label', { class: 'cell' },
        h('span', { class: 'cell-icon' }, icon('agent')),
        h('span', { class: 'cell-text' }, h('span', null, a.agent.name || a.agent.id), h('span', { class: 'desc clip' }, a.agent.id, a.enabled === false ? ' · disabled by the operator' : '')),
        allowed),
    ];
  }));
}

function policiesSection(policies) {
  if (!policies.length) return group('Standing rules', h('div', { class: 'cell' }, h('span', { class: 'cell-text' }, h('span', { class: 'desc' }, 'None yet. Turn on “Make this a standing rule” when you answer, and the agent won’t need to ask again.'))));
  return group('Standing rules', policies.map((p) => h('div', { class: 'cell' },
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
