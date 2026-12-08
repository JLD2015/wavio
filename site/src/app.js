// The landing page's behaviour: nothing here is needed to read the page.
document.documentElement.classList.add('js');

// The navigation bar gains its frosted background once the page moves.
const nav = document.getElementById('nav');
if (nav) {
  const stick = () => nav.classList.toggle('stuck', window.scrollY > 8);
  stick();
  window.addEventListener('scroll', stick, { passive: true });
}

// Sections ease in as they come into view; siblings follow one another.
const reveals = document.querySelectorAll('.reveal');
if ('IntersectionObserver' in window) {
  const seen = new IntersectionObserver((entries) => {
    for (const e of entries) {
      if (!e.isIntersecting) continue;
      e.target.classList.add('in');
      seen.unobserve(e.target);
    }
  }, { rootMargin: '0px 0px -8% 0px' });
  for (const el of reveals) {
    const sibs = [...el.parentElement.children].filter((c) => c.classList.contains('reveal'));
    el.style.setProperty('--d', Math.min(sibs.indexOf(el), 5) * 70 + 'ms');
    seen.observe(el);
  }
} else {
  for (const el of reveals) el.classList.add('in');
}

// The hero is a question, and it takes an answer. Approve goes through
// Face ID first; the phone further down answers in step with it.
const ask = document.getElementById('ask');
const demo = document.getElementById('demo');
if (ask) {
  let timer;
  const set = (state) => {
    ask.dataset.state = state;
    if (demo) demo.dataset.state = state === 'scan' || state === 'signed' ? state : 'ask';
  };
  const answer = (to) => {
    clearTimeout(timer);
    if (to !== 'signed') return set(to);
    set('scan');
    timer = setTimeout(() => set('signed'), 1100);
  };
  for (const btn of ask.querySelectorAll('[data-answer]')) btn.addEventListener('click', () => answer(btn.dataset.answer));
  const phoneBtn = document.getElementById('demo-btn');
  if (phoneBtn) phoneBtn.addEventListener('click', () => { answer('signed'); timer = setTimeout(() => set('ask'), 4200); });
}

// The code window's tabs.
for (const tab of document.querySelectorAll('[role="tab"]')) {
  tab.addEventListener('click', () => {
    for (const other of tab.parentElement.children) {
      const on = other === tab;
      other.setAttribute('aria-selected', String(on));
      document.getElementById(other.getAttribute('aria-controls')).hidden = !on;
    }
  });
}

// Copy buttons.
for (const btn of document.querySelectorAll('[data-copy]')) {
  btn.addEventListener('click', async () => {
    try {
      await navigator.clipboard.writeText(btn.dataset.copy);
      btn.textContent = 'Copied';
      setTimeout(() => { btn.textContent = 'Copy'; }, 1600);
    } catch { /* the commands are selectable text */ }
  });
}

// The waitlist: send the address, then say so in place.
const waitlist = document.getElementById('waitlist');
if (waitlist) {
  const note = waitlist.querySelector('.wl-note');
  const button = waitlist.querySelector('button');
  const say = (state, text) => { waitlist.dataset.state = state; note.textContent = text; };
  waitlist.addEventListener('submit', async (event) => {
    event.preventDefault();
    const email = waitlist.email.value.trim();
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) return say('error', 'That does not look like an email address.');
    button.disabled = true;
    try {
      const res = await fetch(waitlist.action, { method: 'POST', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ email, website: waitlist.website.value }) });
      if (res.status === 422) say('error', 'That does not look like an email address.');
      else if (res.status === 429) say('error', 'Too many tries. Give it a few minutes.');
      else if (!res.ok) throw new Error(String(res.status));
      else say('done', 'You are on the list. We will write once, when it opens.');
    } catch {
      say('error', 'That did not go through. Please try again in a moment.');
    }
    button.disabled = false;
  });
}
