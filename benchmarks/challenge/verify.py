"""Verify challenge snapshots on a trusted checkout. This executes local fixture code."""

import copy
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent
TRUTH = ROOT / ".truth"
RUNNERS = {
    "go": ("run.go", "oracle/main.go", ["go", "run", "./oracle"]),
    "javascript": ("run.js", "oracle.js", ["node", "oracle.js"]),
    "python": ("run.py", "oracle.py", [sys.executable, "-B", "-S", "oracle.py"]),
}


def check(condition, message):
    if not condition:
        raise ValueError(message)


def read(path):
    check(path.is_file() and not path.is_symlink(), f"expected regular file {path}")
    return path.read_bytes()


def inventory():
    groups = defaultdict(list)
    for folder in sorted(ROOT.iterdir()):
        if folder.name.startswith(".") or not folder.is_dir():
            continue
        check(not folder.is_symlink(), f"unexpected symlink {folder.name}")
        case = json.loads(read(folder / "case.json"))
        check(case["id"] == folder.name, f"invalid case ID in {folder.name}")
        check(re.fullmatch("[a-z0-9-]+", case["pair"]), f"invalid pair in {folder.name}")
        check(case["split"] == "holdout", f"wrong split for {folder.name}")
        groups[case["pair"]].append(case)
    check(len(groups) >= 6, "missing a challenge family")
    return groups


def snapshot(folder):
    check(folder.is_dir() and not folder.is_symlink(), f"invalid snapshot {folder}")
    files = {}
    for path in sorted(folder.rglob("*")):
        check(not path.is_symlink(), f"unexpected symlink {path}")
        if not path.is_dir():
            files[path.relative_to(folder).as_posix()] = read(path)
    return files


def trials(table):
    """Reverse batches and independent evidence without deriving any policy decision."""
    batch = table["batch"]
    names = set()
    for row in table["cases"]:
        name, request = row["name"], row["request"]
        check(name not in names, f"duplicate scenario {name}")
        names.add(name)
        expected = row["expect"]
        seeded = row.get("seeded", expected)
        check(("seeded" in row) == (seeded != expected), f"inconsistent witness {name}")
        yield name, request, expected, seeded
        if len(request[batch]) > 1:
            reverse = copy.deepcopy(request)
            reverse[batch].reverse()
            yield name + " (batch reversed)", reverse, expected[::-1], seeded[::-1]
        reordered = copy.deepcopy(request)
        for field in ("receipts", "residents", "changes", "seats", "openings", "invited"):
            if field in reordered:
                reordered[field].reverse()
        for packet in reordered.get("packets", []):
            packet["holds"].reverse()
        if reordered != request:
            yield name + " (evidence reversed)", reordered, expected, seeded


def run(language, files, requests, home):
    adapter, name, command = RUNNERS[language]
    check(name not in files, "adapter collision")
    env = {
        "HOME": str(home),
        "PATH": os.environ["PATH"],
        "GOENV": "off",
        "GOWORK": "off",
        "GOPROXY": "off",
        "GOSUMDB": "off",
        "GOTOOLCHAIN": "local",
        "GOFLAGS": "-mod=readonly",
        "CGO_ENABLED": "0",
    }
    with tempfile.TemporaryDirectory() as scratch:
        for relative, body in {**files, name: read(TRUTH / adapter)}.items():
            dest = Path(scratch) / relative
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(body)
        result = subprocess.run(command, cwd=scratch, env=env, text=True, timeout=90,
                                input=json.dumps(requests), capture_output=True)
    check(result.returncode == 0, f"{language} adapter failed\n{result.stderr[:1500]}")
    return json.loads(result.stdout)


def verify(pair, cases, home):
    check(len(cases) == 2, f"expected two cases for {pair}")
    control, regression = sorted(cases, key=lambda c: len(c["expected"]))
    check(not control["expected"] and len(regression["expected"]) == 1, f"bad labels for {pair}")
    for field in ("title", "language", "suite"):
        check(control[field] == regression[field], f"{pair} differs in {field}")
    table = json.loads(read(TRUTH / (pair + ".json")))
    witnesses = sum("seeded" in row for row in table["cases"])
    size = len(table["cases"])
    check(2 <= witnesses <= size - 2, f"{pair} needs affected and unaffected examples")
    checks = list(trials(table))
    requests = [request for _, request, _, _ in checks]
    heads = []
    base = None
    for case in (control, regression):
        for side in ("base", "head"):
            label = f"{case['id']}/{side}"
            source = snapshot(ROOT / case["id"] / side)
            if side == "base":
                if base is None:
                    base = source
                check(source == base, f"different bases for {pair}")
            else:
                heads.append(source)
                delta = {p for p in source.keys() | base.keys() if source.get(p) != base.get(p)}
                check(len(delta) >= 3, f"{label} needs a multi-file change")
                check(source["POLICY.md"] == base["POLICY.md"], f"{label} changed its contract")
            actual = run(case["language"], source, requests, home)
            check(len(actual) == len(checks), f"{label} returned the wrong number of batches")
            for result, (name, _, expected, seeded) in zip(actual, checks):
                want = seeded if case is regression and side == "head" else expected
                check(result == want, f"{label} {name} returned {result!r}, expected {want!r}")

    anchor = regression["expected"][0]
    path = anchor["path"]
    clean, changed = heads
    check(clean.keys() == changed.keys(), f"{pair} heads have different files")
    check([p for p in clean if clean[p] != changed[p]] == [path], f"{pair} has extra differences")
    a, b = clean[path].splitlines(), changed[path].splitlines()
    lines = [i for i, (left, right) in enumerate(zip(a, b), 1) if left != right]
    check(len(a) == len(b) and lines == [anchor["start"]] == [anchor["end"]],
          f"{pair} difference is outside its reference line")
    print(f"{pair:12} {size:2} scenarios, {witnesses} witnesses, {len(checks):2} requests per snapshot")
    return size, witnesses, len(checks) * 4


def main():
    check(TRUTH.is_dir() and not TRUTH.is_symlink(), "missing reference data")
    with tempfile.TemporaryDirectory() as home:
        rows = [verify(name, cases, home) for name, cases in sorted(inventory().items())]
    size, witnesses, requests = map(sum, zip(*rows))
    print(f"Verified {size} scenarios, {witnesses} witnesses and {requests} requests "
          f"across {4 * len(rows)} snapshots.")


if __name__ == "__main__":
    main()
