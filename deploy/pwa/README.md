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
| `js/ask.js` | An Ask: the card, the full view, every answer type, ask back, later, decline, standing rules |
| `js/app.js` | Screens: sign in, set-up, inbox, history, settings (delivery, devices, agents, rules) |
| `js/enc.js`, `js/db.js`, `js/ui.js` | base64url, synchronous SHA-256, RFC 8785 JSON, ULIDs; IndexedDB; DOM helpers, bottom sheets, switches, haptics |
| `js/icons.js` | Every icon and the mark, drawn as SVG (no icon font, no images) |
| `js/whats-new.js` | "What's fixed": shows `whats-new.json` once, the next time the app opens after a release that fixed something (written by the operator's release process; absent or empty, nothing shows) |

It implements the Client API at the **Full** level (`docs/spec/client-api.md`, section 10),
with a passkey as its signing key (3a) and Web Push (9).

## Design

One decision at a time: the page is quiet so the question is loud. Screenshots of every key
screen, light and dark, are in [`docs/screenshots/`](../../docs/screenshots/).

- **Apple's own system colours** (a design choice): the grey canvas, white cards and blue
  actions of iOS, so the app sits on the phone as if it shipped with it. Other colour appears
  only where it carries meaning: the kind of Ask (question blue, approval indigo, request
  teal, alert red), urgency, and the outcome.
- **The mark is a loop with you in it.** Open, the loop waits for the dot. When you answer,
  and when nothing is waiting, the loop closes around a tick.
- **The inbox is sorted into what needs you now, what is waiting, and what can wait.** Each
  card shows who asks (verified), the question, and the answer the agent recommends.
- **An Ask reads top to bottom as a decision:** who asks, the question, what exactly you are
  approving (every parameter, as signed), the recommendation and its reason, what the agent
  knows (third parties' words set apart as quotations), then your answer.
- **One button at the thumb always says what a tap will send** ("Restart now", "Approve with
  Face ID"). The recommended answer is already selected, so agreeing is one tap. Ask back,
  Later and Decline sit under it and open bottom sheets.
- **It behaves like an app.** Screens push and pop, tabs cross-fade (View Transitions), sheets
  slide up, follow a finger down to close and stay above the keyboard, the text follows the size set in iOS (Dynamic Type),
  nothing selects, zooms or flashes on a tap, a text field shows its caret and no web focus ring on
  a touch screen, small text is in Apple's secondary label colour (4.5:1 or better), amounts read the way the phone writes money and never break across a line, a sheet brings up the keyboard only when it needs text, switches and answers tick the Taptic Engine
  where Safari allows it, a choice in a settings row is a grey value with up-and-down chevrons like iOS's pop-up buttons, on a phone held sideways the answer bar folds into one row, and all of it follows light and dark mode, Increase Contrast (Apple's increased-contrast colours) and Reduce Motion.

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
/tmp/hilpd agent add otto.server@fernhill.example sam@fernhill.example "Otto (servers)"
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
and approves a second device from the first. `tools/pwa-e2e/withdraw.mjs` (on a fresh database, with `CHANNEL=chromium` for notifications) checks that a withdrawn Ask leaves the inbox and that the `closed` push replaces its notification with one that stays showing (Safari revokes a subscription after pushes that end with none) until the app opens. `tools/pwa-e2e/lost-push.mjs` (on a fresh database, `CHANNEL=chromium`) checks that a lost push subscription is noticed on launch and turned back on with one tap. `tools/pwa-e2e/history.mjs` (on a fresh database) checks that an Ask you
answered shows in History at once, before its agent resolves it. `tools/pwa-e2e/approval-params.mjs` checks that an approval shows its parameters exactly as signed (nesting, dots, case, empty objects, bidi overrides). `tools/pwa-e2e/passkey-signin.mjs` (on a fresh database) checks that a passkey alone signs in: after signing out, without a tap when the session ended by itself, and with a clear message when the passkey was revoked. `tools/pwa-e2e/money.mjs` checks that an amount keeps every decimal the agent gave. Web Push delivery itself needs a real browser
and push service, and has not been tested on a phone yet.
