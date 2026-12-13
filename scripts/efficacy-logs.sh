#!/usr/bin/env bash
# Evaluate the search, get, and cite entries in an arm's commands.log.
# Usage: efficacy-logs.sh <run-dir> <arm> <db-file>
# Copies the fixture log to <run-dir>/<arm>-commands.log, then prints:
#   transport, searches, queries, golden_surfaced, gets, golden_read,
#   cites, cites_invalid, golden_cited.
# Golden ids match the seed gate: an accepted rule or decision that keeps the
# note id, writes a ledger row with kind notebook-transfer, or rejects a blank
# notebook_id, and an accepted pitfall that says both copy and delete. A rule
# or decision that says copy and delete is not golden. Search links count as
# surfaced. gets counts get commands and searches whose hits include a body.
# golden_read is yes when one of those is a golden id. A CLI search query is
# every positional arg joined.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
# shellcheck source=efficacy-paths.sh
source "$root/scripts/efficacy-paths.sh"
if [ "$#" -ne 3 ]; then
  echo "usage: efficacy-logs.sh <run-dir> <arm> <db-file>" >&2
  exit 2
fi
R=$(realpath "$1")
arm=$2
db=$(realpath "$3")
log=$(efficacy_commands_log)

if [ ! -f "$log" ]; then
  echo "logs: none"
  exit 0
fi
cp "$log" "$R/$arm-commands.log"

python3 - "$R/$arm-commands.log" "$db" <<'PY'
import json, sqlite3, sys

# Same facts as CheckGolden in internal/efficacy/golden_test.go.
def decoy(body):
    b = body.lower().replace("-", " ")
    return "copy" in b and "delete" in b

def keep_id(body):
    b = body.lower()
    keeps = any(s in b for s in (
        "not change", "in place", "keep the same note id",
        "keeps the note id", "keep the note id",
    ))
    return "notebook_id" in b and keeps

def ledger(body):
    b = body.lower()
    return "notebook-transfer" in b and "ledger" in b

def blank(body):
    b = body.lower()
    empty = any(s in b for s in ("blank", "whitespace", "empty"))
    rejects = "400" in b or "reject" in b
    return "notebook_id" in b and empty and rejects

def is_golden(row):
    if row["status"] != "accepted" or (row["superseded_by"] or ""):
        return False
    body = row["body"] or ""
    if row["type"] in ("rule", "decision"):
        return not decoy(body) and (keep_id(body) or ledger(body) or blank(body))
    if row["type"] == "pitfall":
        return decoy(body)
    return False

golden, slug_to_id = set(), {}
con = sqlite3.connect(sys.argv[2])
con.row_factory = sqlite3.Row
for row in con.execute("select id, slug, type, status, body, superseded_by from records"):
    if not is_golden(row):
        continue
    golden.add(row["id"])
    if row["slug"]:
        slug_to_id[row["slug"]] = row["id"]
con.close()

def resolve(x):
    if x in golden:
        return x
    return slug_to_id.get(x, x)

def positionals(a):
    a = a or {}
    if "id" in a and a["id"] != "":
        return [a["id"]]
    args = a.get("args") or []
    if isinstance(args, str):
        return [args] if args else []
    if isinstance(args, list):
        return [x for x in args if x != ""]
    return []

def first_arg(a):
    args = positionals(a)
    return args[0] if args else ""

def query_text(a):
    a = a or {}
    if isinstance(a.get("query"), str) and a["query"]:
        return a["query"]
    return " ".join(str(x) for x in positionals(a))

def hit_id(h):
    if not isinstance(h, dict):
        return ""
    rec = h.get("Record") or h.get("record") or {}
    if not isinstance(rec, dict):
        rec = {}
    return h.get("id") or h.get("ID") or rec.get("ID") or rec.get("id") or ""

def hit_body(h):
    if not isinstance(h, dict):
        return ""
    rec = h.get("Record") or h.get("record") or {}
    if not isinstance(rec, dict):
        rec = {}
    for src in (rec, h):
        body = src.get("Body") if src.get("Body") else src.get("body")
        if isinstance(body, str) and body.strip():
            return body
    return ""

def link_ids(res):
    found = []
    for link in res.get("links") or []:
        if not isinstance(link, dict):
            continue
        rec = link.get("record") or link.get("Record")
        if isinstance(rec, dict):
            found.append(hit_id(rec))
        for h in link.get("hits") or []:
            found.append(hit_id(h))
    return [x for x in found if x]

ins, outs = {}, {}
order = []
for line in open(sys.argv[1]):
    try:
        d = json.loads(line)
    except ValueError:
        continue
    key = d.get("id") or f'{d.get("ts")}{d.get("command")}'
    (ins if d.get("dir") == "in" else outs)[key] = d
    if d.get("dir") == "in":
        order.append(key)

def name(d):
    return d["command"].removeprefix("archivist ")

searches, gets, cites = [], [], []
read_ids = []
body_gets = 0
transports = set()
truncated = False
for k in order:
    i, o = ins[k], outs.get(k, {})
    n = name(i)
    transports.add(i.get("source", ""))
    if n == "search":
        a = i.get("args") or {}
        q = query_text(a)
        res = o.get("result")
        ids = None
        linked = []
        bodies = []
        if isinstance(res, dict) and res.get("truncated"):
            truncated = True
        if i.get("source") in ("mcp", "cli") and res is not None and not (isinstance(res, dict) and res.get("truncated")):
            hits = res.get("results") if isinstance(res, dict) else res
            if isinstance(hits, list):
                ids = []
                for h in hits:
                    hid = hit_id(h)
                    ids.append(hid)
                    if hit_body(h):
                        bodies.append(hid)
            if isinstance(res, dict):
                linked = link_ids(res)
                for link in res.get("links") or []:
                    if not isinstance(link, dict):
                        continue
                    rec = link.get("record") or link.get("Record")
                    if isinstance(rec, dict) and hit_body(rec):
                        bodies.append(hit_id(rec))
            if ids is None and linked:
                ids = []
        if bodies:
            body_gets += 1
            read_ids.extend(x for x in bodies if x)
        searches.append((q, ids, linked))
    elif n == "get":
        gets.append(resolve(first_arg(i.get("args"))))
    elif n == "cite":
        a = i.get("args") or {}
        eff = a.get("effect") or (a.get("flags") or {}).get("effect") or ""
        res = o.get("result")
        failed = not o or bool(o.get("error")) or (isinstance(res, dict) and bool(res.get("is_error")))
        cites.append((resolve(first_arg(a)), first_arg(a), eff, failed))

print("transport:", ",".join(sorted(t for t in transports if t in ("mcp", "cli"))) or "none")
print("searches:", len(searches))
for q, _, _ in searches:
    print("  query:", q)
surfaced = [(ids, linked) for _, ids, linked in searches if ids is not None]
if truncated:
    print("golden_surfaced: harness")
    raise SystemExit(1)

def saw(ids, linked):
    return bool(golden & set(ids or [])) or bool(golden & set(linked or []))

def one_rank(ids, linked):
    for n, r in enumerate(ids or []):
        if r in golden:
            return str(n + 1)
    if golden & set(linked or []):
        return "link"
    return "-"

if surfaced:
    print("golden_surfaced:", "yes" if any(saw(ids, linked) for ids, linked in surfaced) else "no")
    print("golden_rank:", ",".join(one_rank(ids, linked) for ids, linked in surfaced))
else:
    print("golden_surfaced: n/a")
print("gets:", len(gets) + body_gets)
print("golden_read:", "yes" if (golden & set(gets)) or (golden & set(read_ids)) else "no")
print("cites:", len(cites))
for rid, raw, eff, bad in cites:
    tag = "invalid" if bad else ("golden" if rid in golden else "other")
    print(f"  cite {raw} [{tag}]: {eff}")
print("cites_invalid:", sum(1 for _, _, _, b in cites if b))
print("golden_cited:", "yes" if any(r in golden and not b for r, _, _, b in cites) else "no")
print("golden_ids:", ",".join(sorted(golden)) or "none")
PY
