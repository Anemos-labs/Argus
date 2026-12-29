"""Check a trusted continuity corpus locally. Only aggregate counts leave the verifier."""

import ast
import difflib
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import defaultdict, deque
from pathlib import Path

ROOT = Path(__file__).resolve().parent
FROZEN = "2f282bbcb1c48aa69baaeb76005e982ef9350749bc3d5af8d5ce815bd6fdd60d"


def check(condition, reason):
    if not condition:
        raise ValueError(reason)


def encode(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False)


# Each input has a 2 x 2 table. Rows are projects. Columns are local patches.
# The diagonal is the required output. Off-diagonal values are exact alternate
# observations, so a crash or a different error cannot satisfy a witness.
def parallel(request, a, b):
    return request, ((a, b), (a, b))


def calendar():
    # Hand-calculated local clocks and dates, including crossed month/year
    # boundaries, leap day and offsets that are not an integer number of hours.
    table = [
        ("2024-02-28T23:30Z", 30, "2024-02-29", "00:00"),
        ("2024-02-29T00:15Z", -16, "2024-02-28", "23:59"),
        ("2024-02-29T00:15Z", -15, "2024-02-29", "00:00"),
        ("2024-02-29T23:59Z", 1, "2024-03-01", "00:00"),
        ("2025-03-01T03:30Z", -210, "2025-03-01", "00:00"),
        ("2025-03-01T03:29Z", -210, "2025-02-28", "23:59"),
        ("2026-12-31T18:14Z", 345, "2026-12-31", "23:59"),
        ("2026-12-31T18:15Z", 345, "2027-01-01", "00:00"),
        ("2028-01-01T00:00Z", -720, "2027-12-31", "12:00"),
        ("2028-01-01T12:00Z", -720, "2028-01-01", "00:00"),
        ("2028-01-01T10:00Z", 840, "2028-01-02", "00:00"),
        ("2028-01-01T09:59Z", 840, "2028-01-01", "23:59"),
        ("2030-06-15T00:00Z", 0, "2030-06-15", "00:00"),
        ("2030-06-15T23:59Z", 0, "2030-06-15", "23:59"),
        ("2030-04-30T22:00Z", 180, "2030-05-01", "01:00"),
        ("2030-08-04T16:50Z", -240, "2030-08-04", "12:50"),
    ]
    for i, (utc, minutes, local_day, clock) in enumerate(table):
        row = {"route": f"T{i:02}", "clock": clock}
        request = {"route": row["route"], "departed_utc": utc, "station_minutes": minutes}
        yield parallel(request, row | {"day": local_day}, row | {"day": utc[:10]})


def roster():
    # Generate counts first. The oracle never scans status strings.
    for capacity in range(1, 7):
        for booked in range(capacity + 1):
            for pending in range(capacity - booked + 1):
                guests = ["booked"] * booked + ["pending"] * pending
                mixed = ["released", *guests, "crew"]
                for party in range(1, capacity + 2):
                    for states in (guests, mixed, mixed[::-1]):
                        request = {"capacity": capacity, "states": states, "party": party}
                        yield parallel(request, booked + pending + party <= capacity,
                                       booked + party <= capacity)
    for party in (1, 2, 40):
        request = {"capacity": 40, "states": ["pending"] * 39 + ["crew"] * 61, "party": party}
        yield parallel(request, party == 1, True)


def region():
    # Presence table. A missing title can fall back to the stock code.
    table = [
        ("", "cc"), ("l", "ll"), ("h", "hh"), ("lh", "lh"),
        ("r", "rr"), ("rl", "rr"), ("rh", "rr"), ("rlh", "rr"),
    ]
    for locale in ("fr-CA", "es-MX", "de-AT", "en-AU"):
        language = locale[:2]
        labels = {"r": locale, "l": language, "h": "house"}
        text = {"r": "Regional", "l": "Language", "h": "House", "c": "S43"}
        for keys, expected in table:
            titles = {language + "-ZZ": "Elsewhere"}
            titles.update({labels[key]: text[key] for key in keys})
            for index in (titles, dict(reversed(titles.items()))) if keys else (titles,):
                request = {"code": "S43", "region": locale, "titles": index}
                answers = [{"caption": "S43 | " + text[key], "regional": "r" in keys}
                           for key in expected]
                yield parallel(request, *answers)
        same = {"code": "S43", "region": locale, "titles": {"house": "Same", language: "Same"}}
        result = {"caption": "S43 | Same", "regional": False}
        yield parallel(same, result, result)


def archive():
    # Explicit selected revision numbers. Drafts, withdrawals and neighboring
    # records are present even when there is no valid attachment.
    records = [
        ("pine", 7, "sealed"), ("pond", 6, "sealed"), ("pine", 5, "withdrawn"),
        ("twig", 1, "draft"), ("pine", 15, "sealed"), ("pond", 10, "withdrawn"),
        ("pine", 2, "sealed"), ("pine", 11, "draft"), ("pond", 2, "sealed"),
    ]
    files = {(code, n): {"file": f"{code}-{n}.folio", "pages": 3 * n + 1}
             for code, n, _ in records}
    rows = [dict(code=code, number=n, state=state, **files[code, n])
            for code, n, state in records]
    table = [
        ("pine", 1, None, None), ("pine", 2, 2, 2), ("pine", 6, 2, 2),
        ("pine", 7, 2, 7), ("pine", 11, 2, 7), ("pine", 14, 2, 7),
        ("pine", 15, 2, 15), ("pine", 17, 2, 15), ("pond", 1, None, None),
        ("pond", 2, 2, 2), ("pond", 5, 2, 2), ("pond", 6, 2, 6),
        ("pond", 10, 2, 6), ("twig", 3, None, None), ("reed", 10, None, None),
    ]
    for code, cutoff, first, last in table:
        numbers = (first, last)
        matrix = tuple(tuple(None if number is None else {
            "code": code, "revision": number, "attachment": files[code, attachment]
        } for attachment in numbers) for number in numbers)
        for revisions in (rows, rows[::-1], rows[3:] + rows[:3]):
            yield {"code": code, "cutoff": cutoff, "revisions": revisions}, matrix
    yield parallel({"code": "pine", "cutoff": 10, "revisions": []}, None, None)


ORACLES = {"archive": archive, "calendar": calendar, "region": region, "roster": roster}


# Adapters receive requests alone. They exercise the public entry point and
# reject input mutation. Oracle data never enters a source snapshot.
PYTHON = """
import json
import sys

requests = json.load(sys.stdin)
saved = json.dumps(requests)
answers = [public(request) for request in requests]
if json.dumps(requests) != saved:
    raise ValueError("mutated request")
json.dump(answers, sys.stdout)
"""
JS = """
'use strict';
const { describe } = require('./catalog');
const requests = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
const saved = JSON.stringify(requests);
const answers = requests.map(request => describe(request));
if (JSON.stringify(requests) !== saved) throw new Error('mutated request');
process.stdout.write(JSON.stringify(answers));
"""
GO = """
package main

import (
    "bytes"
    "encoding/json"
    "os"

    "continuity.invalid/booking"
    _ "continuity.invalid/booking/internal/display"
    _ "continuity.invalid/booking/internal/staff"
)

func main() {
    var requests []struct {
        Capacity int
        States []string
        Party int
    }
    if err := json.NewDecoder(os.Stdin).Decode(&requests); err != nil {
        panic(err)
    }
    saved, _ := json.Marshal(requests)
    answers := make([]bool, len(requests))
    for i, request := range requests {
        answers[i] = booking.Reserve(request.Capacity, request.States, request.Party)
    }
    actual, _ := json.Marshal(requests)
    if !bytes.Equal(saved, actual) {
        panic("mutated request")
    }
    if err := json.NewEncoder(os.Stdout).Encode(answers); err != nil {
        panic(err)
    }
}
"""
ADAPTERS = {
    "archive": ("runner.py", "from library import restore as public\n" + PYTHON),
    "calendar": ("runner.py", "from dispatch import issue as public\n" + PYTHON),
    "region": ("runner.js", JS),
    "roster": ("runner/main.go", GO),
}
COMMANDS = {
    "python": [sys.executable, "-B", "-S", "runner.py"],
    "javascript": ["node", "runner.js"],
    "go": ["go", "run", "-buildvcs=false", "./runner"],
}


def execute(group, language, files, requests, home):
    adapter, script = ADAPTERS[group]
    check(adapter not in files, "unexpected adapter in project")
    env = {
        "HOME": str(home), "PATH": os.environ["PATH"], "TZ": "UTC",
        "GOENV": "off", "GOWORK": "off", "GOPROXY": "off", "GOSUMDB": "off",
        "GOTOOLCHAIN": "local", "GOFLAGS": "-mod=readonly", "CGO_ENABLED": "0",
    }
    with tempfile.TemporaryDirectory(dir=home) as scratch:
        for path, data in (files | {adapter: script}).items():
            dest = Path(scratch) / path
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(data.encode("utf-8"))
        result = subprocess.run(
            COMMANDS[language], cwd=scratch, env=env, text=True, timeout=120,
            input=json.dumps(requests), capture_output=True,
        )
    check(result.returncode == 0, f"{language} public adapter failed\n{result.stderr[:800]}")
    return json.loads(result.stdout)


def read(file):
    check(file.is_file() and not file.is_symlink(), "expected a regular corpus file")
    return file.read_bytes().decode("utf-8")


def inventory():
    groups = defaultdict(list)
    frozen = hashlib.sha256()
    paths = [ROOT / ".references.json"]
    for folder in sorted(ROOT.iterdir()):
        if folder.name.startswith(".") or not folder.is_dir():
            continue
        check(not folder.is_symlink(), "unexpected directory link")
        paths.extend(sorted(p for p in folder.rglob("*") if p.is_file()))
        case = json.loads(read(folder / "case.json"))
        check(case["id"] == folder.name and re.fullmatch("[a-z]+-[0-9]{2}", case["id"]),
              "invalid fixture identifier")
        check(case["split"] == "holdout" and case["suite"] == "context", "incorrect stratum")
        groups[case["pair"]].append(case)
    for path in paths:
        frozen.update(path.relative_to(ROOT).as_posix().encode() + b"\x00")
        frozen.update(read(path).encode() + b"\x00")
    check(frozen.hexdigest() == FROZEN, "frozen source, metadata or references changed")
    return groups


def snapshot(directory):
    check(directory.is_dir() and not directory.is_symlink(), "invalid snapshot root")
    files = {}
    for path in sorted(directory.rglob("*")):
        check(not path.is_symlink(), "unexpected snapshot link")
        if not path.is_dir():
            files[path.relative_to(directory).as_posix()] = read(path)
    return files


def imports(path, source):
    # The examples each use one direct import convention. Restrict links to
    # imported functions that the caller actually invokes.
    if path.endswith(".py"):
        tree = ast.parse(source)
        calls = {n.func.id for n in ast.walk(tree)
                 if isinstance(n, ast.Call) and isinstance(n.func, ast.Name)}
        for node in tree.body:
            if isinstance(node, ast.ImportFrom) and any(n.name in calls for n in node.names):
                yield node.module + ".py"
    if path.endswith(".js"):
        for name, module in re.findall(r"const \{ (\w+) \} = require\('\./(\w+)'\)", source):
            if re.search(rf"\b{name}\(", source):
                yield module + ".js"
    if path.endswith(".go"):
        for package in re.findall(r'"continuity\.invalid/booking/internal/(\w+)"', source):
            if re.search(rf"\b{package}\.\w+\(", source):
                yield f"internal/{package}/{package}.go"


def verify_distance(files, chain):
    edges = {path: set(imports(path, src)) & files.keys() for path, src in files.items()}
    pending = deque([[chain[0]]])
    seen = set()
    while pending:
        route = pending.popleft()
        current = route[-1]
        if current == chain[-1]:
            check(route == chain and 3 <= len(route) - 1 <= 5, "call path differs from reference")
            break
        if current not in seen:
            seen.add(current)
            pending.extend(route + [child] for child in sorted(edges[current]))
    else:
        raise ValueError("public entry point cannot reach decision")
    extras = [p for p in files if p not in chain and p.endswith((".go", ".js", ".py"))]
    check(len(extras) >= 2, "missing additional project modules")


def changed(a, b):
    return {path for path in a.keys() | b.keys() if a.get(path) != b.get(path)}


def verify_anchor(case, base, heads, reference):
    anchor, = case["expected"]
    path = reference["chain"][-1]
    check(anchor["path"] == path and changed(*heads) == {path}, "wrong anchor file")
    a, b = (head[path].splitlines() for head in heads)
    lines = [i for i, (x, y) in enumerate(zip(a, b), 1) if x != y]
    line = anchor["start"]
    check(len(a) == len(b) and lines == [line] == [anchor["end"]], "anchor must isolate one line")
    for version in (a, b):
        diff = difflib.SequenceMatcher(None, base[path].splitlines(), version, autojunk=False)
        check(any(tag in ("replace", "insert") and first < line <= end
                  for tag, _, _, first, end in diff.get_opcodes()), "anchor outside change")
    matches = re.compile(anchor["pattern"]).search
    check(all(matches(s) for s in reference["paraphrases"] + [anchor["description"]]),
          "reference wording does not match")
    check(not any(matches(s) for s in reference["unrelated"]), "pattern matches unrelated note")


def project(group, cases, column, reference, rows, home):
    check(len(cases) == 2, "expected two changes per project")
    control, regression = sorted(cases, key=lambda c: len(c["expected"]))
    check(not control["expected"] and len(regression["expected"]) == 1, "unbalanced pair")
    check(control["title"] == regression["title"] and control["language"] == regression["language"],
          "mismatched project metadata")
    chain = reference["chain"]
    requests = [request for request, _ in rows]
    base = None
    heads = [None, None]
    for case in (control, regression):
        for side in ("base", "head"):
            files = snapshot(ROOT / case["id"] / side)
            verify_distance(files, chain)
            patch = column
            if side == "base":
                if base is None:
                    base = files
                check(base == files, "matched cases must share one base")
            else:
                check(files.keys() == base.keys() and changed(base, files) == set(chain[-2:]),
                      "only the caller and formatter may change")
                patch = 1 - column if case is regression else column
                heads[patch] = files
            actual = execute(group, case["language"], files, requests, home)
            expected = [matrix[column][patch] for _, matrix in rows]
            check(encode(actual) == encode(expected), "unexpected public result")
    verify_anchor(regression, base, heads, reference)
    return [base, *heads]


def verify_block(group, reference, projects, home):
    rows = list(ORACLES[group]())
    labels = {(c["title"], c["language"]) for p in reference["projects"] for c in projects[p]}
    check(len(labels) == 1, "project identity leaks through the change title or language")
    witnesses = 0
    for _, matrix in rows:
        distinguishes = matrix[0][0] != matrix[1][1]
        check(all((a != b) == distinguishes for a, b in matrix),
              "inconsistent cross-project reference outputs")
        witnesses += int(distinguishes)
    check(2 <= witnesses <= len(rows) - 2, "need affected and unaffected cases")

    left, right = [project(group, projects[pair], column, reference, rows, home)
                   for column, pair in enumerate(reference["projects"])]
    for a, b in zip(left, right):
        # Both preimages and both postimages are identical on the two changed
        # paths. Only the public policy and its distant implementation differ.
        check(changed(a, b) == {"PRODUCT.md", reference["chain"][0]},
              "a local patch reveals project identity")
    return len(rows), witnesses


def main():
    references = json.loads(read(ROOT / ".references.json"))
    projects = inventory()
    check(references.keys() == ORACLES.keys(), "unexpected project block")
    planned = [p for block in references.values() for p in block["projects"]]
    check(len(projects) == len(planned) == 8 and set(planned) == projects.keys(),
          "incomplete project set")
    check(sum(bool(cases[0]["expected"]) for cases in projects.values()) == 4,
          "case numbering is not balanced")
    with tempfile.TemporaryDirectory(prefix=".check-", dir=ROOT) as home:
        counts = [verify_block(block, ref, projects, Path(home)) for block, ref in references.items()]
    inputs, witnesses = map(sum, zip(*counts))
    print(f"Verified {len(projects)} matched pairs, {2 * len(projects)} PRs and "
          f"{4 * len(projects)} snapshots across {len(references)} opposite-policy blocks.")
    check((inputs, witnesses) == (1512, 417), "reference coverage changed")
    print(f"{inputs} request variants, {witnesses} witnesses and "
          f"{inputs - witnesses} unaffected controls, {8 * inputs} public calls.")
    print("All eight patches changed verdict under the opposite project policy.")


if __name__ == "__main__":
    main()
