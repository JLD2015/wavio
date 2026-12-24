// The passkey on the server's domain: it signs approvals, vouches for devices
// and signs the person in. The WebAuthn challenge is the SHA-256 of what is
// signed.
import { call, discover } from './api.js';
import { b64url, unb64url, sha256, canonical } from './enc.js';

export const supported = () => !!(window.PublicKeyCredential && navigator.credentials);

// Fetch the options before the tap: Safari wants create() to start from the
// tap itself, with no network wait in between.
// The rp id comes from discovery; it is fetched with the options, before
// any tap, so sign() itself never waits on the network.
let rpId = location.hostname;
export async function prepare() {
  const cfg = await discover();
  if (cfg.webauthn && cfg.webauthn.rp_id) rpId = cfg.webauthn.rp_id;
}

export async function registrationOptions() {
  await prepare();
  const { data } = await call('POST', '/webauthn/register/options', {});
  return data.publicKey;
}

export async function register(opts, name) {
  const publicKey = {
    ...opts,
    challenge: unb64url(opts.challenge),
    user: { ...opts.user, id: unb64url(opts.user.id) },
    excludeCredentials: (opts.excludeCredentials || []).map((c) => ({ ...c, id: unb64url(c.id) })),
  };
  const cred = await navigator.credentials.create({ publicKey });
  const res = cred.response;
  const json = {
    id: cred.id,
    rawId: b64url(cred.rawId),
    type: cred.type,
    authenticatorAttachment: cred.authenticatorAttachment || undefined,
    response: {
      clientDataJSON: b64url(res.clientDataJSON),
      attestationObject: b64url(res.attestationObject),
      transports: res.getTransports ? res.getTransports() : [],
    },
    clientExtensionResults: cred.getClientExtensionResults ? cred.getClientExtensionResults() : {},
  };
  const { data } = await call('POST', '/webauthn/register', name ? { credential: json, name } : { credential: json });
  return data;
}

// Sign exact bytes (a string, as UTF-8) or an object in canonical form. Synchronous up to navigator.credentials.get(), so
// it can run straight from a tap.
export function sign(payload, credentialIds = []) {
  return assertion({
    challenge: sha256(typeof payload === 'string' ? payload : canonical(payload)),
    rpId,
    userVerification: 'required',
    timeout: 120000,
    allowCredentials: credentialIds.map((id) => ({ type: 'public-key', id: unb64url(id) })),
  });
}

// Sign in: the browser offers the passkeys it holds for this server, and the
// one the person picks says who they are.
export function signIn(opts, signal) {
  return assertion({ ...opts, challenge: unb64url(opts.challenge) }, signal);
}

function assertion(publicKey, signal) {
  return navigator.credentials.get({ publicKey, signal }).then((cred) => ({
    type: 'webauthn',
    credential_id: b64url(cred.rawId),
    client_data_json: b64url(cred.response.clientDataJSON),
    authenticator_data: b64url(cred.response.authenticatorData),
    signature: b64url(cred.response.signature),
  }));
}

// What an approval made under HILP 2027-01 signs.
export function oldResponsePayload(ask, principal, r) {
  return {
    action_digest: ask.action ? ask.action.digest : null,
    agent: ask.agent,
    ask: ask.id,
    at: r.at,
    follow_up: r.follow_up || null,
    hilp: '2027-01',
    mode: ask.mode,
    outcome: r.outcome,
    principal,
    purpose: 'hilp.response',
    response: r.rid,
    standing_rule: r.standing_rule || null,
    value: r.value === undefined ? null : r.value,
  };
}

export const selfVerifyPayload = (device, principal) =>
  ({ device, principal, purpose: 'hilp.device.self-verify' });

export const verifyPayload = (device, keyId, principal) =>
  ({ device, key_id: keyId, principal, purpose: 'hilp.device.verify' });
