#!/usr/bin/env python3
"""Extract every numeric field observation from recorded traffic.

Feeds the numeric-width audit: for each field name, every literal value ever observed, so the
decision rules can be measured against a descriptor's ground truth.

Deliberately reads the RECORDED artefacts (baseline + journal) rather than the live system. The
question is "what can a migration know from what it recorded", and the answer must not depend on
the system still being up.

Usage: extract-numvalues.py [out.json]
"""
import json
import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else ROOT / "out" / "numvalues.json"

# A JSON number, optionally quoted (protobuf-JSON quotes 64-bit ints to avoid precision loss,
# and that spelling is itself evidence — see bigquery.decide).
NUM = re.compile(r'"([A-Za-z_][A-Za-z0-9_]*)"\s*:\s*(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?|"[-]?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?")\s*[,}]')


def harvest(text, values):
    for m in NUM.finditer(text):
        name, raw = m.group(1), m.group(2)
        values.setdefault(name, set()).add(raw)


def main():
    values = {}
    sources = []

    # 1. The recorded baselines: entry-point responses and every observed edge argument.
    for p in sorted((ROOT / "out").glob("baseline*.json")):
        try:
            data = json.loads(p.read_text())
        except (json.JSONDecodeError, OSError):
            continue
        n = 0
        for obs in data:
            for sig in obs.get("signals", []):
                harvest(sig.get("value", ""), values)
                n += 1
        sources.append(f"{p.name}: {n} signal(s)")

    # 2. The journal: raw request/reply bodies for every downstream edge.
    jp = ROOT / "journal" / "journal.jsonl"
    if jp.exists():
        n = 0
        for line in jp.read_text().splitlines():
            line = line.strip()
            if not line:
                continue
            try:
                rec = json.loads(line)
            except json.JSONDecodeError:
                continue
            for k in ("body", "reply"):
                if rec.get(k):
                    harvest(json.dumps(rec[k]), values)
                    n += 1
        sources.append(f"journal.jsonl: {n} body/reply")

    # 3. The case fixtures: inputs a migration also has on hand.
    cases = 0
    for p in sorted((ROOT / "testdata").glob("cases*.json")):
        try:
            data = json.loads(p.read_text())
        except (json.JSONDecodeError, OSError):
            continue
        harvest(json.dumps(data), values)
        cases += 1
    sources.append(f"{cases} case fixture(s)")

    out = [
        {"field": name, "raw": sorted(vals)}
        for name, vals in sorted(values.items())
    ]
    OUT.parent.mkdir(parents=True, exist_ok=True)
    OUT.write_text(json.dumps(out, indent=2) + "\n")

    print("sources:")
    for s in sources:
        print("  " + s)
    print(f"\nnumeric fields observed: {len(out)} -> {OUT}")
    for o in out[:12]:
        print(f"  {o['field']:24} {len(o['raw']):2} value(s)  e.g. {o['raw'][:3]}")


if __name__ == "__main__":
    main()
