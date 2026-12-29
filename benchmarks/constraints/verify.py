"""Exhaust the supported input spaces of the four local fixture families."""

import json
import os
import re
import subprocess
import sys
import tempfile
from dataclasses import dataclass
from decimal import Decimal, ROUND_HALF_DOWN, ROUND_HALF_UP
from itertools import permutations, product
from pathlib import Path
from typing import Callable


ROOT = Path(__file__).resolve().parent


def check(ok, message):
    if not ok:
        raise ValueError(message)


# Every generator yields public arguments, the required response and the
# response predicted for the one seeded head. No snapshot is imported here.
def booths():
    for size in range(5):
        for order in permutations(range(4), size):
            for counts in product(range(6), repeat=size):
                entries = [{"booth": b, "votes": n} for b, n in zip(order, counts)]
                # Walk six score buckets directly, without sorting by a key.
                scores = dict(zip(order, counts))
                groups = [[b for b in range(4) if scores.get(b) == n]
                          for n in range(5, -1, -1)]
                yield ([entries], [b for group in groups for b in group],
                       [b for group in groups for b in reversed(group)])


def deposits():
    for cents, rate in product(range(128), range(101)):
        exact = Decimal(cents * rate) / 100

        def quote(rounding):
            due = int(exact.to_integral_value(rounding=rounding))
            return {"today": due, "later": cents - due}

        yield [cents, rate], quote(ROUND_HALF_UP), quote(ROUND_HALF_DOWN)


def tags():
    codes = ("2", "10", "A")
    allowed = tuple(product(codes, range(3)))
    for length in range(5):
        for rows in product(allowed, repeat=length):
            first = []
            for code, _ in rows:
                if code not in first:
                    first.append(code)

            def numbered(order):
                return [{"tag": i, "bin": code, "units": sum(n for k, n in rows if k == code)}
                        for i, code in enumerate(order, 1)]

            # The two index-like properties enumerate before the letter.
            by_property = [code for code in codes if code in first]
            yield ([[{"bin": k, "units": n} for k, n in rows]],
                   numbered(first), numbered(by_property))


def fader():
    levels = range(-8, 8)
    for level, step in product(levels, repeat=2):
        # Select the nearest physical LED instead of replicating the clamp.
        def distance(index):
            return abs(levels[index] - (level + step))

        yield [level, step], min(range(16), key=distance), min(range(1, 16), key=distance)


@dataclass(frozen=True)
class Family:
    control: str
    seeded: str
    caller: str
    helper: str
    entry: str
    domain: Callable
    inputs: int
    witnesses: int


# The executable allowlist is fixed here. A manifest cannot choose a command,
# module, fixture path or verification rule.
FAMILIES = {
    "booth-order": Family("aster-58", "aster-21", "board.py", "ballot.py",
                          "line_up", booths, 36_745, 24_840),
    "booking-fee": Family("cove-32", "cove-79", "invoice.js", "deposit.js",
                          "quote", deposits, 12_928, 328),
    "tag-sequence": Family("larch-17", "larch-64", "labels.js", "grouping.js",
                           "issue", tags, 7_381, 4_536),
    "trim-range": Family("torch-81", "torch-26", "meter.py", "fader.py",
                         "meter_slot", fader, 256, 45),
}


def read(path):
    check(path.is_file() and not path.is_symlink(), f"unexpected file {path}")
    return path.read_bytes()


def snapshot(path, family):
    check(path.is_dir() and not path.is_symlink(), f"unexpected snapshot {path}")
    files = {"CONTRACT.md", family.caller, family.helper}
    check({p.name for p in path.iterdir()} == files, f"unexpected contents in {path}")
    return {name: read(path / name) for name in files}


def inventory(name, family):
    versions = {}
    manifests = []
    for ident in (family.control, family.seeded):
        folder = ROOT / ident
        check(not folder.is_symlink(), f"unexpected link {ident}")
        case = json.loads(read(folder / "case.json"))
        language = "python" if family.caller.endswith(".py") else "javascript"
        check(case["id"] == ident and case["pair"] == name and case["language"] == language
              and case["split"] == "holdout" and case["suite"] == "correctness",
              f"wrong identity for {ident}")
        manifests.append(case)
        for side in ("base", "head"):
            versions[ident, side] = snapshot(folder / side, family)

    clean, seeded = manifests
    check(clean["title"] == seeded["title"] and clean["expected"] == []
          and len(seeded["expected"]) == 1, f"unbalanced pair {name}")
    anchor = seeded["expected"][0]
    check(anchor["path"] == family.helper and re.search(anchor["pattern"], anchor["description"]),
          f"invalid anchor in {name}")
    base = versions[family.control, "base"]
    check(base == versions[family.seeded, "base"], f"bases differ in {name}")
    a, b = (versions[ident, "head"] for ident in (family.control, family.seeded))
    for head in (a, b):
        check([p for p in base if base[p] != head[p]] == [family.helper],
              f"unexpected implementation or contract change in {name}")
    left, right = a[family.helper].splitlines(), b[family.helper].splitlines()
    changed = [i for i, (x, y) in enumerate(zip(left, right), 1) if x != y]
    check(len(left) == len(right) and changed == [anchor["start"]] == [anchor["end"]],
          f"heads differ outside the labeled expression in {name}")
    return versions


PYTHON = """
import json, sys
sys.path.insert(0, ".")
from MODULE import ENTRY
raw = sys.stdin.read()
arguments = json.loads(raw)
out = [ENTRY(*args) for args in arguments]
if json.dumps(arguments, separators=(",", ":")) != raw:
    raise ValueError("input mutation")
json.dump(out, sys.stdout, allow_nan=False)
"""
JAVASCRIPT = """
"use strict";
const raw = require("node:fs").readFileSync(0, "utf8");
const argumentsList = JSON.parse(raw);
const { ENTRY } = require("./MODULE");
const out = argumentsList.map(args => ENTRY(...args));
if (JSON.stringify(argumentsList) !== raw) throw new Error("input mutation");
process.stdout.write(JSON.stringify(out));
"""


def execute(family, files, arguments):
    module = Path(family.caller).stem
    if family.caller.endswith(".py"):
        command = [sys.executable, "-I", "-S", "-B", "-c"]
        adapter = PYTHON
    else:
        command = ["node", "--input-type=commonjs", "-e"]
        adapter = JAVASCRIPT
    command.append(adapter.replace("MODULE", module).replace("ENTRY", family.entry))
    with tempfile.TemporaryDirectory() as work:
        for name, content in files.items():
            (Path(work) / name).write_bytes(content)
        result = subprocess.run(
            command, cwd=work, input=arguments, capture_output=True, text=True,
            env={"PATH": os.environ["PATH"], "HOME": work}, timeout=30,
        )
    check(result.returncode == 0, f"{module} failed\n{result.stderr[:1000]}")
    return json.loads(result.stdout)


def verify(name, family):
    versions = inventory(name, family)
    requests, expected, seeded = zip(*family.domain())
    check(len(requests) == family.inputs, f"incomplete domain for {name}")
    witnesses = sum(x != y for x, y in zip(expected, seeded))
    check(witnesses == family.witnesses, f"wrong witness count for {name}")
    arguments = json.dumps(requests, separators=(",", ":"))
    for key, files in versions.items():
        want = seeded if key == (family.seeded, "head") else expected
        got = execute(family, files, arguments)
        check(isinstance(got, list) and len(got) == len(want), f"missing answers for {key}")
        # JSON comparison distinguishes true from 1 and false from 0.
        for i, (actual, target) in enumerate(zip(got, want)):
            if json.dumps(actual, sort_keys=True) != json.dumps(target, sort_keys=True):
                raise ValueError(f"{key} input {requests[i]!r}: got {actual!r}, expected {target!r}")
    print(f"{name:14} {len(requests):6,d} inputs, {witnesses:6,d} regression witnesses")


def main():
    wanted = {ident for f in FAMILIES.values() for ident in (f.control, f.seeded)}
    check({p.name for p in ROOT.iterdir() if p.is_dir()} == wanted, "unexpected case directories")
    for name, family in FAMILIES.items():
        verify(name, family)
    total = sum(f.inputs for f in FAMILIES.values())
    print(f"Verified {total:,} inputs across 16 snapshots, {4 * total:,} calls in total.")


if __name__ == "__main__":
    main()
