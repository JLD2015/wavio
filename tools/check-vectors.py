#!/usr/bin/env python3
"""Check the 2.0 test vectors (docs/spec/2.0/vectors/) with the agents' helper, ops/tools/wavio.py.
The server's own check of them is internal/server/vectors_test.go."""
import datetime, json, os, sys
root = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..")
sys.path.insert(0, os.path.join(root, "ops", "tools"))
import wavio

path = os.path.join(root, "docs", "spec", "2.0", "vectors")
bad = n = 0


def report(name, want, got, why=""):
    global bad, n
    n += 1
    if want != got:
        bad += 1
        print("FAIL %s: want %s, got %s %s" % (name, want, got, why))


for c in json.load(open(os.path.join(path, "actions.json")))["cases"]:
    report(c["name"], c["same"], wavio.same(c["a"], c["b"]))
v = json.load(open(os.path.join(path, "approvals.json")))
now = datetime.datetime.fromisoformat(v["now"].replace("Z", "+00:00"))
for c in v["cases"]:
    try:
        wavio.check_approval(c["signed"], c["proof"], v["keys"], v["expect"], v["expect"]["action"], now=now)
        got, why = True, ""
    except ValueError as e:
        got, why = False, str(e)
    report(c["name"], c["ok"], got, why)
print("%d vectors, %d failed" % (n, bad))
sys.exit(1 if bad else 0)
