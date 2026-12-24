#!/usr/bin/env python3
"""Wavio helper for scheduled tasks: ask the owner, read his answers, close the loop.
Speaks HILP 2.0 (https://wavio.dev/spec/).

The agent's token is a network secret of the cloud environment for the Wavio host: the
egress proxy adds the Authorization header, so this script never sees or sends it. (For a
local test only, WAVIO_TOKEN may be set.) Requires curl; `check` also needs the Python
package `cryptography`.

  python3 tools/wavio.py me
  python3 tools/wavio.py open [--topic server/audit] [--key <key>] [--mode live|test] [--all] [--days 31]
  python3 tools/wavio.py get <ask id>
  python3 tools/wavio.py ask <file.json | -> [--replaces <ask id> [--response <id>]]
                                                       # the Ask's `key` makes this safe to repeat
  python3 tools/wavio.py use <ask id> [--response <id>] [--type <action type> --params '<json>']
                                                       # spend the answer, just before acting on it
  python3 tools/wavio.py resolve <ask id> --text "what was done" [--response <id>] [--result done|not_done|partly_done]
                                  [--rule-kept "what my instructions now say" | --rule-not-kept "why not"]
  python3 tools/wavio.py withdraw <ask id> --reason "what changed"
                                                       # the Ask leaves his inbox and lock screen
  python3 tools/wavio.py update <ask id> <file.json | ->
  python3 tools/wavio.py follow-up <ask id> <file.json | ->
  python3 tools/wavio.py tasks <topic> on|off          # may he start a task in this topic
  python3 tools/wavio.py check <ask id> --pins <file.json> --type <action type> --params '<json>'
                                                       # after `use`: check his signature without trusting the server
  python3 tools/wavio.py ulid

Every command prints JSON. Exit status: 0 ok (after `use`: act, now, once), 1 refused or failed
check, 2 the server could not be reached (change nothing you would have asked about; retry next
run), 3 on `use`: this answer was already spent, so don't act: look at what was done, and resolve.

The pins of `check` are kept with the program that acts, never fetched from the server:
{"rp_id": "inbox.wavio.dev", "origin": "https://inbox.wavio.dev", "agent": "...", "principal":
"...", "key_ids": ["<thumbprint of his passkey>", ...]}. Before acting, also record the Ask's id
in your own store, and refuse one that is already there.
"""
import argparse, base64, datetime as dt, hashlib, json, os, subprocess, sys, time

URL = os.environ.get("WAVIO_URL", "https://inbox.wavio.dev").rstrip("/")
VERSION = "2.0-draft"


class Unreachable(Exception):
    pass


class Refused(Exception):
    def __init__(self, detail, status=None, data=None):
        super().__init__(detail)
        self.status, self.data = status, data if isinstance(data, dict) else {}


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
    if code >= 500 or code == 0:
        raise Unreachable("HTTP %d %s" % (code, text[:300]))
    try:
        data = json.loads(text) if text.strip() else None
    except ValueError:
        data = None
        if code < 400:
            raise Unreachable("HTTP %d, not JSON: %s" % (code, text[:300]))
    if code == 401:
        raise Refused("401: the environment's Wavio network secret is missing or wrong (If Wavio can't be used; never work around it)", code, data)
    if code >= 400:
        d = data if isinstance(data, dict) else {}
        raise Refused("HTTP %d %s: %s" % (code, d.get("code", ""), d.get("detail") or d.get("title") or text[:300]), code, data)
    return code, data


def ulid():
    c = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
    n = (int(time.time() * 1000) << 80) | int.from_bytes(os.urandom(10), "big")
    return "".join(c[(n >> (5 * i)) & 31] for i in range(25, -1, -1))


def q(s):
    from urllib.parse import quote
    return quote(s, safe="")


def load(src):
    return json.load(sys.stdin if src == "-" else open(src))


def drop(d):
    return {k: v for k, v in d.items() if v is not None}


def summary(v):
    """An Ask without the bulk: signatures and the log stay out."""
    out = {k: v.get(k) for k in ("id", "key", "topic", "kind", "mode", "urgency", "state", "title", "revision", "created", "expires",
                                 "deferred_until", "always", "used")}
    for k in ("detail", "facts", "action", "follow_up", "resolution", "withdrawal", "previous"):
        if v.get(k) is not None:
            out[k] = v[k]
    slim = lambda r: r and {k: x for k, x in r.items() if k not in ("signed", "proof")}
    out["response"] = slim(v.get("response"))
    if v.get("responses"):
        out["responses"] = [slim(r) for r in v["responses"]]
    for k in ("differs", "may_interrupt"):
        if k in v:
            out[k] = v[k]
    return out


def cmd_open(a):
    path = "/asks?state=" + ("all" if a.all else "open")
    if a.topic:
        path += "&topic=" + q(a.topic)
    if a.key:
        path += "&key=" + q(a.key)
    if a.days:
        path += "&since=" + q((dt.datetime.now(dt.timezone.utc) - dt.timedelta(days=a.days)).strftime("%Y-%m-%dT%H:%M:%SZ"))
    asks = call("GET", path)[1]["asks"]
    return {"asks": [x for x in asks if not a.mode or x.get("mode") == a.mode]}


def cmd_ask(a):
    ask = load(a.file)
    if a.replaces:
        ask["replaces"] = a.replaces
    if a.response:
        ask["response"] = a.response
    code, v = call("POST", "/asks", ask)
    return dict(summary(v), new=code == 201)


def event(ask_id, body):
    body = dict(body, id=body.get("id") or ulid())
    v = call("POST", "/asks/%s/events" % ask_id, body)[1]
    return {"id": ask_id, "event": body["id"], "state": v.get("state"), "replayed": bool(v.get("replayed"))}


def cmd_use(a):
    body = drop({"type": "use", "response": a.response})
    if (a.type is None) != (a.params is None):
        raise Refused("--type and --params go together: the action you are about to execute")
    if a.type:
        body["action"] = {"type": a.type, "params": json.loads(a.params)}
    try:
        out = event(a.ask, body)
    except Refused as e:
        if e.status == 409 and e.data.get("code") == "used":
            return dict(ask=a.ask, act=False, why="already spent: look at what was done, then resolve"), 3
        raise
    if out["replayed"]:
        return dict(out, act=False, why="already spent, perhaps by this very call before a retry: look at what was done, then resolve"), 3
    return dict(out, act=True), 0


def cmd_resolve(a):
    body = drop({"type": "resolve", "text": a.text, "result": a.result, "response": a.response})
    if a.rule_kept or a.rule_not_kept:
        body["rule"] = {"kept": bool(a.rule_kept), "text": a.rule_kept or a.rule_not_kept}
    return event(a.ask, body)


# ---- check: his signature, against pins of your own ----

def b64u(b):
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def unb64u(s):
    return base64.urlsafe_b64decode(s + "=" * (-len(s) % 4))


def strict(data):
    """JSON in which no member appears twice and every number is one."""
    def pairs(items):
        d = dict(items)
        if len(d) != len(items):
            raise ValueError("a member appears twice")
        return d

    def bad(x):
        raise ValueError(x + " is not JSON")
    return json.loads(data, object_pairs_hook=pairs, parse_constant=bad)


def same(a, b):
    """Whether two JSON values have the same RFC 8785 form (1 and 1.0 do; 1, "1" and true don't)."""
    num = lambda v: isinstance(v, (int, float)) and not isinstance(v, bool)
    if num(a) and num(b):
        if max(abs(a), abs(b)) > 2 ** 53 and (isinstance(a, int) or isinstance(b, int)):
            return False  # not exact: such a number is sent as a string
        return float(a) == float(b)
    if type(a) is not type(b):
        return False
    if isinstance(a, dict):
        return a.keys() == b.keys() and all(same(a[k], b[k]) for k in a)
    if isinstance(a, list):
        return len(a) == len(b) and all(map(same, a, b))
    return a == b


def when(s):
    return dt.datetime.fromisoformat(s.replace("Z", "+00:00"))


def thumbprint(jwk):
    return b64u(hashlib.sha256(json.dumps({k: jwk[k] for k in ("crv", "kty", "x", "y")}, separators=(",", ":"), sort_keys=True).encode()).digest())


MEMBERS = {"format", "ask", "revision", "agent", "principal", "mode", "expires", "shown", "action", "response", "outcome", "at"}
SHOWN = {"title", "detail", "facts", "recommendation", "follow_up"}


def check_approval(signed, proof, keys, pins, action, ask=None, now=None):
    """Agent API, 'For whoever moves the money'. Returns the signed approval, or raises ValueError."""
    from cryptography.exceptions import InvalidSignature
    from cryptography.hazmat.primitives import hashes
    from cryptography.hazmat.primitives.asymmetric import ec
    key = next((k for k in keys if k.get("credential_id") == proof.get("credential_id")), None)
    if proof.get("type") != "webauthn" or not key:
        raise ValueError("not signed with one of his passkeys")
    if thumbprint(key["jwk"]) not in pins["key_ids"]:
        raise ValueError("the signing key is not one of the pinned keys")
    if key.get("revoked"):
        raise ValueError("the signing key was revoked")
    raw, client, auth = unb64u(signed), unb64u(proof["client_data_json"]), unb64u(proof["authenticator_data"])
    cd = strict(client)
    if cd.get("type") != "webauthn.get" or cd.get("origin") != pins["origin"] or cd.get("crossOrigin"):
        raise ValueError("signed on another site")
    if cd.get("challenge") != b64u(hashlib.sha256(raw).digest()):
        raise ValueError("the signature is not over these bytes")
    if auth[:32] != hashlib.sha256(pins["rp_id"].encode()).digest() or len(auth) < 37 or auth[32] & 0x05 != 0x05:
        raise ValueError("the passkey did not verify him")
    pub = ec.EllipticCurvePublicNumbers(int.from_bytes(unb64u(key["jwk"]["x"]), "big"), int.from_bytes(unb64u(key["jwk"]["y"]), "big"), ec.SECP256R1()).public_key()
    try:
        pub.verify(unb64u(proof["signature"]), auth + hashlib.sha256(client).digest(), ec.ECDSA(hashes.SHA256()))
    except InvalidSignature:
        raise ValueError("the signature is wrong")
    ap = strict(raw)  # only now: what follows is what he signed
    follow = (ap.get("shown") or {}).get("follow_up") if isinstance(ap.get("shown"), dict) else None
    if set(ap) != MEMBERS or not isinstance(ap["shown"], dict) or set(ap["shown"]) != SHOWN or (follow is not None and set(follow) != {"detail", "facts"}):
        raise ValueError("a member is missing or unknown")
    if ap["format"] != "hilp-approval-1" or ap["outcome"] != "approved":
        raise ValueError("not an approval")
    if ap["mode"] != "live":
        raise ValueError("a test answer never authorizes a live action")
    if ap["agent"] != pins["agent"] or ap["principal"] != pins["principal"]:
        raise ValueError("signed for another agent, or by another person")
    if ask and ap["ask"] != ask:
        raise ValueError("signed for another Ask")
    if when(ap["expires"]) <= (now or dt.datetime.now(dt.timezone.utc)):
        raise ValueError("the approval has expired")
    if not same(ap["action"], action):
        raise ValueError("the action differs from the one he signed")
    return ap


def cmd_check(a):
    pins, action = load(a.pins), {"type": a.type, "params": strict(a.params)}
    v = call("GET", "/asks/" + a.ask)[1]
    r = v.get("response") or {}
    if not r.get("signed") or not r.get("proof"):
        return {"ok": False, "ask": a.ask, "why": "no signed approval"}
    keys = call("GET", "/principals/%s/keys" % q(pins["principal"]))[1]["keys"]
    try:
        ap = check_approval(r["signed"], r["proof"], keys, pins, action, a.ask)
    except (ValueError, KeyError, TypeError) as e:
        return {"ok": False, "ask": a.ask, "why": str(e)}
    return {"ok": True, "ask": ap["ask"], "response": ap["response"], "action": ap["action"], "at": ap["at"]}


def main():
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    s = p.add_subparsers(dest="cmd", required=True)
    s.add_parser("me"); s.add_parser("ulid")
    o = s.add_parser("open"); o.add_argument("--topic"); o.add_argument("--key"); o.add_argument("--mode", choices=["live", "test"])
    o.add_argument("--all", action="store_true", help="closed Asks too (resolved, expired, withdrawn)")
    o.add_argument("--days", type=int, help="only Asks that changed in the last N days")
    g = s.add_parser("get"); g.add_argument("ask")
    k = s.add_parser("ask"); k.add_argument("file"); k.add_argument("--replaces", help="close this Ask and open the new one in one step")
    k.add_argument("--response", help="with --replaces: the id of the answer you read on it")
    n = s.add_parser("use"); n.add_argument("ask"); n.add_argument("--response"); n.add_argument("--type"); n.add_argument("--params")
    r = s.add_parser("resolve"); r.add_argument("ask"); r.add_argument("--text", required=True)
    r.add_argument("--response"); r.add_argument("--result", choices=["done", "not_done", "partly_done"], default="done")
    rule = r.add_mutually_exclusive_group(); rule.add_argument("--rule-kept"); rule.add_argument("--rule-not-kept")
    w = s.add_parser("withdraw"); w.add_argument("ask"); w.add_argument("--reason", required=True)
    u = s.add_parser("update"); u.add_argument("ask"); u.add_argument("file")
    f = s.add_parser("follow-up"); f.add_argument("ask"); f.add_argument("file")
    t = s.add_parser("tasks"); t.add_argument("topic"); t.add_argument("on", choices=["on", "off"])
    c = s.add_parser("check"); c.add_argument("ask"); c.add_argument("--pins", required=True)
    c.add_argument("--type", required=True); c.add_argument("--params", required=True)
    a = p.parse_args()
    status = 0
    try:
        if a.cmd == "me": out = call("GET", "/me")[1]
        elif a.cmd == "ulid": out = {"ulid": ulid()}
        elif a.cmd == "open": out = cmd_open(a)
        elif a.cmd == "get": out = summary(call("GET", "/asks/" + a.ask)[1])
        elif a.cmd == "ask": out = cmd_ask(a)
        elif a.cmd == "use": out, status = cmd_use(a)
        elif a.cmd == "resolve": out = cmd_resolve(a)
        elif a.cmd == "withdraw": out = event(a.ask, {"type": "withdraw", "reason": a.reason})
        elif a.cmd == "update": out = event(a.ask, dict(load(a.file), type="update"))
        elif a.cmd == "follow-up": out = event(a.ask, dict(load(a.file), type="follow_up"))
        elif a.cmd == "tasks": out = call("PUT", "/topics/" + q(a.topic).replace("%2F", "/"), {"tasks": a.on == "on"})[1] or {"topic": a.topic, "tasks": a.on == "on"}
        elif a.cmd == "check":
            out = cmd_check(a)
            status = 0 if out["ok"] else 1
    except Unreachable as e:
        out, status = {"error": "unreachable", "detail": str(e)}, 2
    except Refused as e:
        out, status = drop({"error": "refused", "code": e.data.get("code"), "detail": str(e),
                            "ask": summary(e.data["ask"]) if isinstance(e.data.get("ask"), dict) else None}), 1
    print(json.dumps(out, ensure_ascii=False, indent=1))
    sys.exit(status)


if __name__ == "__main__":
    main()
