# The HILP web app (PWA)

Caddy serves this folder at `https://<HILP_HOST>/app/`. It is the HILP client: plain HTML,
CSS and ES modules, no build step, no framework and no third-party code, so what is in this
folder is exactly what runs. `/app/client.json` is not here: `hilpd` serves the app's OAuth
client metadata document, so that it always names this server's origin.

| File | What it does |
| --- | --- |
| `index.html`, `app.css`, `manifest.webmanifest`, `icons/` | The shell, installable to the Home Screen |
| `sw.js` | Service worker: caches the shell for offline use, shows Web Push notifications, opens the Ask on a tap |
| `js/api.js` | Discovery, sign-in (a passkey alone, or OAuth 2.1 + PKCE with the password), rotating refresh tokens serialized with a Web Lock |
| `js/sync.js` | Sync with long-polling while open, the badge, the answer outbox |
| `js/passkey.js` | Passkey registration, self-verification, and A2 signatures over the canonical response payload |
| `js/push.js` | Web Push subscription and pusher registration |
| `js/ask.js` | An Ask: the card, the full view, every answer type, approving and signing, ask back, later, decline |
| `js/task.js` | The person starts: a task for an agent, or something that should hold from now on |
| `js/app.js` | Screens: sign in, set-up, the two lists (Waiting, Done), the way from one Ask to the next, settings |
| `js/enc.js`, `js/db.js`, `js/ui.js` | base64url, synchronous SHA-256, RFC 8785 JSON, ULIDs; IndexedDB; DOM helpers, bottom sheets, switches, haptics |
| `js/icons.js` | Every icon and the mark, drawn as SVG (no icon font, no images) |
| `js/whats-new.js` | "What's fixed": shows `whats-new.json` once, the next time the app opens after a release that fixed something (written by the operator's release process; absent or empty, nothing shows) |

It implements the Client API at the **Full** level (`docs/spec/client-api.md`, section 10),
with a passkey as its signing key (3a) and Web Push (9).

## Design

One decision at a time: the page is quiet so the question is loud. Screenshots of every key
screen, light and dark, are in [`docs/screenshots/`](../../docs/screenshots/).

Redesigned from scratch on 2026-12-23, at the owner's request. The idea is the mark's own:
**the wave is your agents, the dot is you.**

- **The wave runs across the top of the lists and ends at you**, the blue dot, which opens
  Settings. It runs while something waits, turns red and quick when it can't wait, and lies
  flat when all is quiet. After an answer it leaves the dot again, towards the agent.
- **Ink on a bare page, and two colours that mean something.** Blue is you: the dot, what you
  have chosen, the button that sends it, what you can tap. Red is what can't wait (and what
  can't be undone). Amber warns and green confirms, in small print only. Kinds of Ask have no
  colour or icon; the sentence says it ("Otto (servers) needs your approval").
- **Every agent has a voice:** a small wave drawn from its address (`voice()` in
  `js/icons.js`), the same everywhere.
- **First in line is large.** The list opens with a headline that says how things stand ("One
  thing can't wait. Five things can."), then the first Ask on ink (on red when critical), then
  the rest as plain rows, each with one line that reads as a sentence ("Otto (servers) suggests
  Restart now"). What can wait sits last. *Waiting* and *Done* are the only two lists.
- **One after the other.** An answer brings up the next Ask in line by itself; "3 more" at the
  top passes one over. Low-priority Asks are never brought up this way after others. Back is
  always the list.
- **An Ask reads top to bottom as a decision:** who asks, the question, the slip you sign (every
  parameter, as signed, torn off along a wave), the suggestion and its reason, what the agent
  knows (third parties' words set apart as quotations), then your answer. The chosen answer
  turns to ink and carries the dot.
- **What an answer rarely needs waits behind a small button:** a note, your own words,
  what should hold from now on. Each opens its box in place.
- **One button at the thumb always says what a tap will send** ("Restart now", "Approve with
  Face ID", "Send R 18 500,00"). The suggested answer is already selected, so agreeing is one tap. Ask back,
  Later and Decline sit under it and open bottom sheets.
- **The keyboard never hides what you type.** An Ask is exactly as tall as what can be seen, so
  its text scrolls between the bar and the send button; the box in use comes into view by itself.
- **Settings is a short list that says how things stand**, each row a screen; every change
  saves itself. A device waiting for approval shows on the lists too.
- **On a wide screen** (900 points and up: an iPad on its side, a Mac) the list stays beside the Ask.
- **It behaves like an app.** Screens push and pop, the next Ask rises, lists cross-fade (View
  Transitions), sheets slide up, follow a finger down to close and stay above the keyboard, the
  text follows the size set in iOS (Dynamic Type; at the largest sizes a value moves under its label, and
  headings and bars stop growing before a word breaks), nothing selects, zooms or flashes on a tap, a
  text field shows its caret and no web focus ring on a touch screen, small text has a contrast
  of 4.5:1 or better, amounts read and are typed the way the phone writes money (a comma or a point) and never break across a line,
  a sheet brings up the keyboard only when it needs text, switches and answers tick the Taptic
  Engine where Safari allows it, on a phone held sideways the answer bar folds into one row, and
  all of it follows light and dark mode, Increase Contrast and Reduce Motion (the wave stands still).

`tools/pwa-icons.mjs` redraws the icons in `icons/` from the mark (a wave carrying a dot):
the Home Screen icons, the maskable one for Android, the notification badge, and `icon.svg`,
the drawing itself. `icons/favicon.svg` is the mark alone and follows light and dark tabs.

## Using it

1. Open `https://<HILP_HOST>/app/`. If you have a passkey here, *Sign in with passkey* is all
   there is to it. For a new account, choose *Use password* and sign in on the server's own page.
2. **On iPhone or iPad:** Share, then *Add to Home Screen*, and open HILP from the icon.
   Notifications need this (iOS 16.4 or later); in Safari's tab they are not offered.
3. Create a passkey (Face ID or Touch ID). Your first device is trusted at once. On a later
   device, choose *I already have a HILP passkey* if your passkey syncs there (iCloud
   Keychain, Google Password Manager); otherwise create one and approve the device from one
   you already use (Settings, Devices: the codes on both screens must match).
4. Turn on notifications.

## Limits of a web app, and what the app does about them

- **Push on iOS only after Add to Home Screen.** The app shows that step instead of a
  notification button until it is installed.
- **Every push must show a notification** (Safari and Chrome revoke the subscription
  otherwise), so the server sends no silent pushes: an Ask answered on another device leaves
  its notification until this app is next opened, when it is cleared and the badge reset.
- **Notification buttons** are not supported by Safari, so every answer is given in the app.
- **No background work when closed.** The offline alert ("your server has not answered since
  …") appears when the app is opened, not on its own; watch the server from outside
  as well.
- **Passkeys may sync** between your devices through your platform's password manager. That is
  what lets a new device verify itself; every A2 signature still needs Face ID, Touch ID or
  the device code, and the server checks it.
- **Tokens live in IndexedDB**, not the Keychain: a refresh token lasts 90 days, rotates on
  every use and is revoked with the device (Settings, Devices, Remove).
- **Answers offline** are kept in an outbox with their response id, time and passkey
  signature fixed at the tap, and sent when the app is next open and online (iOS has no
  background sync).

## Testing locally

No TLS needed: passkeys and service workers work on `http://localhost`.

```sh
go build -o /tmp/hilpd ./cmd/hilpd
export HILP_DB=/tmp/hilp.db HILP_DEV=1 HILP_PUBLIC_URL=http://localhost:8443 HILP_LISTEN=127.0.0.1:8080
/tmp/hilpd principal add sam@fernhill.example "Sam"    # password: pw-test-123456 for the test
/tmp/hilpd agent add --may-interrupt=yes otto.server@fernhill.example sam@fernhill.example "Otto (servers)"
/tmp/hilpd serve &
node tools/pwa-dev.mjs &                       # http://localhost:8443/app/
AGENT_TOKEN=hag_… node tools/pwa-e2e/e2e.mjs   # needs Playwright with Chromium
```

`tools/pwa-e2e/shots.mjs` takes the screenshots in `docs/screenshots/`: it poses as an
installed iPhone app, has three agents ask (add `otto.accounts@…` and `otto.home@…` the same
way and pass their tokens as `ACCOUNTS_TOKEN` and `HOME_TOKEN`), and walks every key screen in
light and dark.

The end-to-end test signs in twice with virtual passkeys, has an agent ask a question, an
A2 approval, an alert, a TEST amount, a form and a request, answers each (the approval with a
passkey signature the server verifies), answers offline and checks the outbox delivers once,
and approves a second device from the first. `tools/pwa-e2e/withdraw.mjs` (on a fresh database, with `CHANNEL=chromium` for notifications) checks that a withdrawn Ask leaves the inbox and that the `closed` push replaces its notification with one that stays showing (Safari revokes a subscription after pushes that end with none) for some seconds while the app is open, or until it opens. `tools/pwa-e2e/resume.mjs` (on a fresh database, outside quiet hours) checks that coming back on screen syncs afresh even when a long-poll hangs. `tools/pwa-e2e/lost-push.mjs` (on a fresh database, `CHANNEL=chromium`) checks that a lost push subscription is noticed on launch and turned back on with one tap. `tools/pwa-e2e/flow.mjs` (on a fresh database) checks the way from one Ask to the next, that nothing is cut off on the smallest iPhone at a large text size, and the wide layout. `tools/pwa-e2e/typing.mjs` (on a fresh database) checks with a simulated iPhone keyboard that the box and the send button stay in view and nothing jumps. `tools/pwa-e2e/history.mjs` (on a fresh database) checks that an Ask you
answered shows in History at once, before its agent resolves it. `tools/pwa-e2e/approval-params.mjs` checks that an approval shows its parameters exactly as signed (nesting, dots, case, empty objects, bidi overrides). `tools/pwa-e2e/passkey-signin.mjs` (on a fresh database) checks that a passkey alone signs in: after signing out, without a tap when the session ended by itself, and with a clear message when the passkey was revoked. `tools/pwa-e2e/answers.mjs` (on a fresh database) checks that an amount typed with a comma or a point is sent as meant, and that dates and forms read in words. `tools/pwa-e2e/money.mjs` checks that an amount keeps every decimal the agent gave. `tools/pwa-e2e/hilp2.mjs` (on a fresh database) checks what HILP 2.0 added, with an agent that uses `ops/tools/wavio.py`: an approval that works only once it was read, a change sent back, one use, “From now on”, an Ask that changed while it was answered, Later, and tasks. `tools/pwa-e2e/draft.mjs` (on a fresh database) checks that what was typed and chosen stays when the agent changes the Ask meanwhile. `tools/pwa-e2e/critical.mjs` (on a fresh database) checks that opening a critical Ask is reported each time it starts again, which stops its repeats. `tools/pwa-e2e/signout.mjs` (on a fresh database) checks that an answer not yet sent waits, through signing out, for the person who gave it, and that nothing else of theirs is left on the screen. Web Push delivery itself needs a real browser
and push service, and has not been tested on a phone yet.
