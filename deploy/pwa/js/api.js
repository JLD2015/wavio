// The Client API: discovery, OAuth 2.1 sign-in with PKCE, tokens, requests.
// Used by the page and by the service worker, so no DOM here.
import { kv, asks, wipe, restore } from './db.js';
import { b64url, sha256, randomB64url } from './enc.js';

export const VERSION = '2.0-draft';
const OLD = '2027-01'; // for an answer that an older version of the app left in the outbox
const ORIGIN = self.location.origin;
const BASE = new URL('../', import.meta.url).pathname; // "/app/"
export const CLIENT_ID = ORIGIN + BASE + 'client.json';
export const REDIRECT_URI = ORIGIN + BASE + 'callback';

export class ApiError extends Error {
  constructor(status, code, detail, data) {
    super(detail || code || 'HTTP ' + status);
    this.data = data || null;
    this.status = status;
    this.code = code;
  }
}
export class SignedOut extends Error {}

// ---- Discovery ----

export async function discover() {
  const cached = await kv.get('config');
  // One cached by an older version of the app doesn't say how passkeys sign in.
  if (cached && 'passkey_options_endpoint' in cached && cached.fetched > Date.now() - 6 * 3600e3) return cached;
  // The PWA is served by the server it talks to, so discovery starts at its
  // own origin; a delegating document is still followed, as the spec says.
  let doc = await getJSON(ORIGIN + '/.well-known/hilp');
  if (doc.hilp && !doc.hilp.versions && doc.hilp.server) doc = await getJSON(doc.hilp.server + '/.well-known/hilp');
  const h = doc.hilp || {};
  if (!(h.versions || []).includes(VERSION)) throw new ApiError(0, 'unsupported_version', `This server does not speak HILP ${VERSION}.`);
  const as = await getJSON(h.authorization_server + '/.well-known/oauth-authorization-server');
  const config = {
    server: h.server,
    client_api: h.client_api,
    features: h.features || [],
    web_push: h.web_push || null,
    webauthn: h.webauthn || null,
    authorization_endpoint: as.authorization_endpoint,
    token_endpoint: as.token_endpoint,
    revocation_endpoint: as.revocation_endpoint,
    passkey_options_endpoint: as.hilp_passkey_options_endpoint || null,
    issuer: as.issuer,
    fetched: Date.now(),
  };
  await kv.set('config', config);
  return config;
}

async function getJSON(url) {
  const r = await fetch(url, { headers: { Accept: 'application/json' }, cache: 'no-store' });
  if (!r.ok) throw new ApiError(r.status, 'discovery', `${url} answered ${r.status}`);
  return r.json();
}

// ---- Sign in ----

export async function beginSignIn(address) {
  const cfg = await discover();
  const verifier = randomB64url(32);
  const state = randomB64url(16);
  await kv.set('pkce', { verifier, state, created: Date.now() });
  const u = new URL(cfg.authorization_endpoint);
  u.search = new URLSearchParams({
    response_type: 'code',
    client_id: CLIENT_ID,
    redirect_uri: REDIRECT_URI,
    code_challenge: b64url(sha256(verifier)),
    code_challenge_method: 'S256',
    state,
    scope: 'hilp',
    ...(address ? { login_hint: address } : {}),
  }).toString();
  // Same-origin navigation: an installed iOS web app stays in its own window.
  location.assign(u.toString());
}

export async function finishSignIn(params) {
  const cfg = await discover();
  const pkce = await kv.get('pkce');
  await kv.del('pkce');
  if (params.get('error')) {
    throw new ApiError(0, params.get('error'), params.get('error') === 'access_denied' ? 'Sign-in was cancelled.' : params.get('error_description') || params.get('error'));
  }
  if (!pkce || params.get('state') !== pkce.state) throw new ApiError(0, 'bad_state', 'This sign-in was not started here. Try again.');
  if (params.get('iss') && params.get('iss') !== cfg.issuer) throw new ApiError(0, 'bad_issuer', 'The sign-in came back from the wrong server.');
  const tok = await tokenRequest(cfg, {
    grant_type: 'authorization_code',
    code: params.get('code'),
    redirect_uri: REDIRECT_URI,
    client_id: CLIENT_ID,
    code_verifier: pkce.verifier,
  });
  await become(tok);
  return tok;
}

// Sign in with a passkey alone: no address, no password, no redirect. The
// options are fetched before the tap (see passkey.js), so this is only the
// exchange of the signed challenge for tokens. A session that ended keeps its
// identity here, so the server can carry on with the same device.
const PASSKEY_GRANT = 'urn:hilp:params:oauth:grant-type:passkey';

export async function passkeyOptions() {
  const cfg = await discover();
  if (!cfg.passkey_options_endpoint) throw new ApiError(0, 'no_passkey_sign_in', 'This server can’t sign you in with a passkey. Use your password.');
  const r = await fetch(cfg.passkey_options_endpoint, { method: 'POST', cache: 'no-store' });
  if (!r.ok) throw new ApiError(r.status, 'options', 'The server refused the sign-in.');
  return (await r.json()).publicKey;
}

export async function passkeySignIn(assertion) {
  const cfg = await discover();
  const id = await kv.get('identity');
  const tok = await tokenRequest(cfg, {
    grant_type: PASSKEY_GRANT,
    client_id: CLIENT_ID,
    assertion: JSON.stringify(assertion),
    ...(id ? { device_id: id.device_id } : {}),
  });
  await become(tok);
  return tok;
}

// Someone signed in. After a session that ended by itself, what the app kept is
// still here: it stays for the same person, and never shows to another.
async function become(tok) {
  const before = await kv.get('identity');
  if (before && before.principal !== tok.principal) {
    await wipe(before.principal);
    await kv.set('tokens', { access: tok.access, refresh: tok.refresh, expires_at: tok.expires_at });
  }
  await kv.set('identity', { device_id: tok.device_id, principal: tok.principal });
  await restore(tok.principal);
}

async function tokenRequest(cfg, form) {
  const r = await fetch(cfg.token_endpoint, {
    method: 'POST',
    headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
    body: new URLSearchParams(form).toString(),
  });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new ApiError(r.status, body.error || 'token', body.error_description || 'The server refused the sign-in.');
  const t = {
    access: body.access_token,
    refresh: body.refresh_token,
    expires_at: Date.now() + (body.expires_in || 3600) * 1000,
  };
  await kv.set('tokens', t);
  return { ...t, device_id: body.device_id, principal: body.principal };
}

// Refresh tokens rotate, and one used twice signs the device out. The page,
// other tabs and the service worker may all want to refresh, so a Web Lock
// makes it one at a time, and whoever gets the lock first re-reads the tokens.
function withLock(fn) {
  if (self.navigator && navigator.locks) return navigator.locks.request('hilp-token', fn);
  return fn();
}

async function accessToken(failed) {
  const t = await kv.get('tokens');
  if (!t) throw new SignedOut();
  if (t.access !== failed && t.expires_at > Date.now() + 60e3) return t.access;
  return withLock(async () => {
    const cur = await kv.get('tokens');
    if (!cur) throw new SignedOut();
    if (cur.access !== failed && cur.expires_at > Date.now() + 60e3) return cur.access;
    const cfg = await discover();
    try {
      const n = await tokenRequest(cfg, { grant_type: 'refresh_token', refresh_token: cur.refresh, client_id: CLIENT_ID });
      return n.access;
    } catch (e) {
      if (e.status === 400 || e.status === 401) { await kv.del('tokens'); throw new SignedOut(); }
      throw e;
    }
  });
}

export async function signedIn() {
  return !!(await kv.get('tokens'));
}

// ---- Requests ----

// What the app keeps is in the form of the protocol it was fetched in: after an
// update that speaks another version, everything is fetched again.
export async function settleVersion() {
  if ((await kv.get('version')) === VERSION) return;
  await asks.clear();
  for (const k of ['cursor', 'settings', 'agents', 'devices', 'me']) await kv.del(k);
  await kv.set('version', VERSION);
}

export async function call(method, path, body, { signal, old = false } = {}) {
  const cfg = await discover();
  const url = path.startsWith('http') ? path : cfg.client_api + path;
  let token = await accessToken();
  for (let attempt = 0; ; attempt++) {
    const r = await fetch(url, {
      method,
      signal,
      headers: {
        Authorization: 'Bearer ' + token,
        'HILP-Version': old ? OLD : VERSION,
        Accept: 'application/json',
        ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      },
      body: body === undefined ? undefined : (typeof body === 'string' ? body : JSON.stringify(body)),
      cache: 'no-store',
    });
    if (r.status === 401 && attempt === 0) { token = await accessToken(token); continue; }
    if (r.status === 401) { await kv.del('tokens'); throw new SignedOut(); }
    const text = await r.text();
    const data = text ? JSON.parse(text) : null;
    if (!r.ok) throw new ApiError(r.status, data && data.code, data && (data.detail || data.title), data);
    return { status: r.status, data };
  }
}

export const get = (p, o) => call('GET', p, undefined, o).then((r) => r.data);

// Signing out keeps this device's passkey: it is how the person signs in again.
export async function signOut() {
  const id = await kv.get('identity');
  try { if (id) await call('DELETE', '/devices/' + encodeURIComponent(id.device_id) + '?keep_passkeys=true'); } catch { /* signed out locally anyway */ }
  await wipe(id && id.principal);
}
