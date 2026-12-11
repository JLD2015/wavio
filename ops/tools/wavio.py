#!/usr/bin/env python3
"""Wavio helper for scheduled tasks: ask the owner, read his answers, close the loop.

The agent's token is a network secret of the cloud environment for the Wavio host: the
egress proxy adds the Authorization header, so this script never sees or sends it. (For a
local test only, WAVIO_TOKEN may be set.) Requires curl; `verify` also needs the Python
package `cryptography`.

  python3 tools/wavio.py me
  python3 tools/wavio.py open [--topic server/audit] [--mode live|test] [--all --days 31]
  python3 tools/wavio.py get <ask id>
  python3 tools/wavio.py ask <file.json | ->            # create (or retry) an Ask
  python3 tools/wavio.py resolve <ask id> --text "what was done" [--response <id>] [--result done|not_done|partly_done]
  python3 tools/wavio.py withdraw <ask id> --reason "what changed" [--superseded-by <ask id>]
                                                       # the Ask leaves his inbox and lock screen
  python3 tools/wavio.py update <ask id> <file.json | ->
  python3 tools/wavio.py follow-up <ask id> <file.json | ->
  python3 tools/wavio.py policies [--topic server/audit]
  python3 tools/wavio.py digest --type <action type> --mode live|test --params '<json>'
  python3 tools/wavio.py verify <ask id> --type <action type> --params '<json>'
  python3 tools/wavio.py ulid

Every command prints JSON. Exit status: 0 ok, 1 refused or failed check, 2 the server could
not be reached (keep the Ask and retry next run; change nothing it would have asked about).
"""
import argparse, base64, datetime as dt, hashlib, json, os, subprocess, sys, time

URL = os.environ.get("WAVIO_URL", "https://inbox.wavio.dev").rstrip("/")
PRINCIPAL = os.environ.get("WAVIO_PRINCIPAL", "jdalton@daltoncollective.com")
VERSION = "2027-01"
CLOSED = {"resolved", "expired", "withdrawn"}


class Unreachable(Exception):
    pass


class Refused(Exception):
    pass


def call(method, path, body=None):
    cmd = ["curl", "-sS", "--max-time", "30", "--retry", "3", "--retry-all-errors", "-X", method,
           "-H", "HILP-Version: " + VERSION, "-H", "Content-Type: application/json",
           "-w", "\n%{http_code}", URL + "/agent/v1" + path]
    if os.environ.get("WAVIO_TOKEN"):
        cmd[1:1] = ["-H", "Authorization: Bearer " + os.environ["WAVIO_TOKEN"]]
    if body is not None:
        cmd += ["--data-binary", "@-"]
    p = subprocess.run(cmd, input=json.dumps(body, ensure_ascii=False).encode() if body is not None else None,
                       capture_output=True)
    if p.returncode != 0:
        raise Unreachable(p.stderr.decode(errors="replace").strip() or "curl exit %d" % p.returncode)
    text, _, code = p.stdout.decode().rpartition("\n")
    code = int(code or 0)
    if code >= 500 or code in (0, 502, 503, 504):
        raise Unreachable("HTTP %d %s" % (code, text[:300]))
    data = json.loads(text) if text.strip() else None
    if code == 401:
        raise Refused("401: the environment's Wavio network secret is missing or wrong (docs/wavio.md, If Wavio can't be used; never work around it)")
    if code >= 400:
        raise Refused("HTTP %d %s" % (code, json.dumps(data, ensure_ascii=False)))
    return code, data


def ulid():
    c = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
    n = (int(time.time() * 1000) << 80) | int.from_bytes(os.urandom(10), "big")
    return "".join(c[(n >> (5 * i)) & 31] for i in range(25, -1, -1))


def jcs(obj):
    # RFC 8785 for the values Wavio uses (strings, integers, booleans, null, objects, arrays).
    def check(v):
        if isinstance(v, float):
            raise SystemExit("put amounts and numbers in action params as decimal strings, not floats")
        if isinstance(v, dict):
            [check(x) for x in v.values()]
        if isinstance(v, list):
            [check(x) for x in v]
    check(obj)
    return json.dumps(obj, sort_keys=True, separators=(",", ":"), ensure_ascii=False).encode()


def b64u(b):
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def unb64u(s):
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


def digest(type_, mode, params):
    return "sha-256=" + b64u(hashlib.sha256(jcs({"mode": mode, "params": params, "type": type_})).digest())


def load(src):
    return json.load(sys.stdin if src == "-" else open(src))


def me():
    return call("GET", "/me")[1]


def summary(v):
    out = {k: v.get(k) for k in ("id", "topic", "kind", "mode", "state", "title", "dedupe", "created", "expires", "merged_into")}
    if v.get("action"):
        out["action"] = v["action"]
    if v.get("follow_up"):
        out["follow_up"] = {k: v["follow_up"].get(k) for k in ("id", "title", "at")}
    out["responses"] = [{k: r.get(k) for k in ("id", "outcome", "value", "standing_rule", "assurance", "by", "at", "received", "follow_up")}
                        for r in v.get("responses") or []]
    if v.get("resolution"):
        out["resolution"] = v["resolution"]
    return out


def cmd_open(a):
    last, since = {}, ""
    while True:
        _, page = call("GET", "/changes?limit=1000" + ("&since=" + since if since else ""))
        for e in page["events"]:
            last[e["ask"]] = e.get("state")
        since = page["cursor"]
        if not page.get("more"):
            break
    found = []
    cutoff = dt.datetime.now(dt.timezone.utc) - dt.timedelta(days=a.days) if a.days else None
    for ask_id, state in last.items():
        if state in CLOSED and not a.all:
            continue
        _, v = call("GET", "/asks/" + ask_id)
        if (v["state"] in CLOSED and not a.all) or v.get("merged_into"):
            continue
        if cutoff and ts(v["created"]) < cutoff:
            continue
        if a.topic and not (v.get("topic") == a.topic or (v.get("topic") or "").startswith(a.topic + "/")):
            continue
        if a.mode and v.get("mode") != a.mode:
            continue
        found.append(summary(v))
    found.sort(key=lambda x: x["created"] or "")
    return {"open": found, "cursor": since}


def cmd_ask(a):
    ask = load(a.file)
    ask.setdefault("hilp", VERSION)
    ask.setdefault("id", ulid())
    ask.setdefault("principal", PRINCIPAL)
    ask.setdefault("mode", "live")
    if "agent" not in ask:
        ask["agent"] = me()["id"]
    if "expires" not in ask:
        if ask.get("kind") == "approval":
            raise SystemExit("an approval needs its own expires (the window it is valid for)")
        ask["expires"] = (dt.datetime.now(dt.timezone.utc) + dt.timedelta(days=14)).replace(microsecond=0).isoformat().replace("+00:00", "Z")
    if ask.get("action"):
        ask["action"]["digest"] = digest(ask["action"]["type"], ask["mode"], ask["action"].get("params", {}))
        ask.setdefault("assurance", "A2")
    code, v = call("PUT", "/asks/" + ask["id"], ask)
    return {"id": ask["id"], "state": v.get("state"), "merged_into": v.get("merged_into"), "retry": code == 200}


def event(ask_id, body):
    body = dict(body, id=body.get("id") or ulid())
    code, v = call("POST", "/asks/%s/events" % ask_id, body)
    return {"id": ask_id, "event": body["id"], "state": v.get("state"), "retry": code == 200}


def es256_verify(jwk, sig, data):
    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.asymmetric import ec
    from cryptography.hazmat.primitives.asymmetric.utils import encode_dss_signature
    from cryptography.exceptions import InvalidSignature
    pub = ec.EllipticCurvePublicNumbers(int.from_bytes(unb64u(jwk["x"]), "big"), int.from_bytes(unb64u(jwk["y"]), "big"),
                                        ec.SECP256R1()).public_key()
    if len(sig) == 64:
        sig = encode_dss_signature(int.from_bytes(sig[:32], "big"), int.from_bytes(sig[32:], "big"))
    try:
        pub.verify(sig, data, ec.ECDSA(hashes.SHA256()))
        return True
    except InvalidSignature:
        return False


def ts(s):
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


def cmd_withdraw(a):
    """Withdraw an Ask he no longer needs to answer. He reads the reason, so one is required
    (or the Ask that replaces it). An Ask he has answered is acted on or resolved instead."""
    if not (a.reason or "").strip() and not a.superseded_by:
        raise Refused("say why it is no longer needed: --reason \"<what changed>\" (he reads it), or --superseded-by <ask id>")
    cur = call("GET", "/asks/" + a.ask)[1]
    if cur.get("state") in CLOSED:
        return summary(cur)  # already closed: nothing to do
    if cur.get("state") == "answered" and not a.even_if_answered:
        raise Refused("he has answered this Ask: act on the answer, or resolve it saying why nothing more was needed")
    return event(a.ask, {k: x for k, x in {"type": "withdraw", "reason": a.reason, "superseded_by": a.superseded_by}.items() if x})


def cmd_verify(a):
    """The checks of the Agent API, 'Before acting on an approval', against the live parameters."""
    params = json.loads(a.params)
    _, v = call("GET", "/asks/" + a.ask)
    fail = []
    act = v.get("action") or {}
    if v.get("kind") != "approval" or not act:
        fail.append("not an approval with an action")
    if v.get("mode") != "live":
        fail.append("mode is %s: a test answer never authorizes a live action" % v.get("mode"))
    if v.get("state") in CLOSED:
        fail.append("the Ask is %s" % v.get("state"))
    want = digest(a.type, "live", params)
    if act.get("digest") != want or act.get("type") != a.type:
        fail.append("the live action differs from the one approved (digest %s, approved %s): ask again" % (want, act.get("digest")))
    rs = [r for r in v.get("responses") or [] if r.get("outcome") == "answered"]
    r = rs[-1] if rs else None
    if not r:
        fail.append("no answer")
    else:
        if r.get("assurance") != "A2" or not r.get("proof"):
            fail.append("the answer is not signed (A2)")
        if ts(r["received"]) > ts(v["expires"]):
            fail.append("answered after the window closed")
        if r.get("by") != v.get("principal"):
            fail.append("answered by %s, not %s" % (r.get("by"), v.get("principal")))
        if a.approve and (r.get("value") or {}).get("option") != a.approve:
            fail.append("the answer is %s, not %s" % (json.dumps(r.get("value")), a.approve))
    if r and r.get("proof") and not fail:
        proof = r["proof"]
        payload = {"action_digest": act.get("digest"), "agent": v["agent"], "ask": v["id"],
                   "at": ts(r["at"]).astimezone(dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
                   "follow_up": r.get("follow_up") or None, "hilp": VERSION, "mode": v["mode"], "outcome": "answered",
                   "principal": v["principal"], "purpose": "hilp.response", "response": r["id"],
                   "standing_rule": r.get("standing_rule") or None, "value": r.get("value")}
        pb = jcs(payload)
        _, keys = call("GET", "/principals/%s/keys" % v["principal"])
        key = next((k for k in keys["keys"] if k.get("key_id") == proof.get("key_id")
                    or (proof.get("credential_id") and k.get("credential_id") == proof.get("credential_id"))), None)
        if not key:
            fail.append("the signing key is not one of the owner's keys")
        else:
            rec = ts(r["received"])
            if not key.get("verified") or ts(key["verified"]) > rec:
                fail.append("the signing key was not verified before the answer")
            if key.get("revoked") and ts(key["revoked"]) <= rec:
                fail.append("the signing key was revoked before the answer")
            sig = unb64u(proof["signature"])
            if proof["type"] == "device-key":
                ok = es256_verify(key["jwk"], sig, pb)
            elif proof["type"] == "webauthn":
                cdj = unb64u(proof["client_data_json"])
                cd = json.loads(cdj)
                ad = unb64u(proof["authenticator_data"])
                ok = (cd.get("type") == "webauthn.get" and cd.get("challenge") == b64u(hashlib.sha256(pb).digest())
                      and cd.get("origin") == key.get("origin") and ad[:32] == hashlib.sha256(key["rp_id"].encode()).digest()
                      and ad[32] & 0x01 and ad[32] & 0x04
                      and es256_verify(key["jwk"], sig, ad + hashlib.sha256(cdj).digest()))
            else:
                ok = False
            if not ok:
                fail.append("the signature does not verify")
    return {"ok": not fail, "ask": a.ask, "response": r and r["id"], "value": r and r.get("value"), "failures": fail}


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    s = p.add_subparsers(dest="cmd", required=True)
    s.add_parser("me"); s.add_parser("ulid")
    o = s.add_parser("open"); o.add_argument("--topic"); o.add_argument("--mode", choices=["live", "test"])
    o.add_argument("--all", action="store_true", help="closed Asks too (resolved, expired, withdrawn)")
    o.add_argument("--days", type=int, help="only Asks created in the last N days")
    g = s.add_parser("get"); g.add_argument("ask")
    k = s.add_parser("ask"); k.add_argument("file")
    r = s.add_parser("resolve"); r.add_argument("ask"); r.add_argument("--text", required=True)
    r.add_argument("--response"); r.add_argument("--result", choices=["done", "not_done", "partly_done"], default="done")
    w = s.add_parser("withdraw"); w.add_argument("ask"); w.add_argument("--reason"); w.add_argument("--superseded-by")
    w.add_argument("--even-if-answered", action="store_true", help="withdraw an Ask he has answered (normally act on or resolve it)")
    u = s.add_parser("update"); u.add_argument("ask"); u.add_argument("file")
    f = s.add_parser("follow-up"); f.add_argument("ask"); f.add_argument("file")
    pol = s.add_parser("policies"); pol.add_argument("--topic")
    d = s.add_parser("digest"); d.add_argument("--type", required=True); d.add_argument("--mode", required=True); d.add_argument("--params", required=True)
    v = s.add_parser("verify"); v.add_argument("ask"); v.add_argument("--type", required=True); v.add_argument("--params", required=True)
    v.add_argument("--approve", default="approve", help="the option id that approves (default approve)")
    a = p.parse_args()
    try:
        if a.cmd == "me": out = me()
        elif a.cmd == "ulid": out = {"ulid": ulid()}
        elif a.cmd == "open": out = cmd_open(a)
        elif a.cmd == "get": out = summary(call("GET", "/asks/" + a.ask)[1])
        elif a.cmd == "ask": out = cmd_ask(a)
        elif a.cmd == "resolve":
            out = event(a.ask, {k: x for k, x in {"type": "resolve", "text": a.text, "result": a.result, "response": a.response}.items() if x})
        elif a.cmd == "withdraw": out = cmd_withdraw(a)
        elif a.cmd == "update": out = event(a.ask, dict(load(a.file), type="update"))
        elif a.cmd == "follow-up": out = event(a.ask, dict(load(a.file), type="follow_up"))
        elif a.cmd == "policies":
            q = "?principal=" + PRINCIPAL + ("&topic=" + a.topic if a.topic else "")
            out = call("GET", "/policies" + q)[1]
        elif a.cmd == "digest": out = {"digest": digest(a.type, a.mode, json.loads(a.params))}
        elif a.cmd == "verify": out = cmd_verify(a)
    except Unreachable as e:
        print(json.dumps({"error": "unreachable", "detail": str(e)})); sys.exit(2)
    except Refused as e:
        print(json.dumps({"error": "refused", "detail": str(e)}, ensure_ascii=False)); sys.exit(1)
    print(json.dumps(out, ensure_ascii=False, indent=1))
    sys.exit(0 if not (a.cmd == "verify" and not out["ok"]) else 1)


if __name__ == "__main__":
    main()
