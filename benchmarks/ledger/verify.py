"""Verify a trusted ledger checkout locally. No project paths or model inputs are accepted."""

import difflib
import hashlib
import importlib.util
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent
FINGERPRINT = "1806568f084cb927b946878d214a5c88bcfab68e79547766f0be3d269225cc03"
sys.dont_write_bytecode = True

PY = """import json
import sys
from report import run

items = json.load(sys.stdin)
saved = json.dumps(items)
answers = [run(item) for item in items]
if json.dumps(items) != saved:
    raise ValueError("request changed")
json.dump(answers, sys.stdout, allow_nan=False)
"""
JS = """'use strict';
const { run } = require('./index');
const input = JSON.parse(require('node:fs').readFileSync(0, 'utf8'));
const before = JSON.stringify(input);
const results = input.map(item => run(item));
if (JSON.stringify(input) !== before) throw new Error('request changed');
process.stdout.write(JSON.stringify(results));
"""
GO = """package main

import (
    "bytes"
    "encoding/json"
    "os"

    "example.invalid/ledger"
)

func main() {
    var items []ledger.Query
    if err := json.NewDecoder(os.Stdin).Decode(&items); err != nil {
        panic(err)
    }
    before, _ := json.Marshal(items)
    answers := make([]any, len(items))
    for i, item := range items {
        answers[i] = ledger.Run(item)
    }
    after, _ := json.Marshal(items)
    if !bytes.Equal(before, after) {
        panic("request changed")
    }
    if err := json.NewEncoder(os.Stdout).Encode(answers); err != nil {
        panic(err)
    }
}
"""
ADAPTERS = {
    "go": ("probe/main.go", GO, ["go", "run", "-buildvcs=false", "./probe"]),
    "javascript": ("probe.js", JS, ["node", "probe.js"]),
    "python": ("probe.py", PY, [sys.executable, "-B", "-S", "probe.py"]),
}


def check(condition, message):
    if not condition:
        raise ValueError(message)


def canonical(value):
    # Preserve the distinction between false, zero, null and an empty list.
    return json.dumps(value, sort_keys=True, allow_nan=False, separators=(",", ":"))


def read(path):
    check(path.is_file() and not path.is_symlink(), "expected an ordinary file")
    return path.read_bytes().decode("utf-8")


def load():
    groups = defaultdict(list)
    digest = hashlib.sha256()
    paths = [ROOT / ".references.json", ROOT / ".checks/contracts.py"]
    check(not (ROOT / ".checks").is_symlink(), "unexpected reference directory link")
    for folder in sorted(ROOT.iterdir()):
        if folder.name.startswith(".") or not folder.is_dir():
            continue
        check(not folder.is_symlink(), "unexpected case link")
        for file in sorted(folder.rglob("*")):
            check(not file.is_symlink(), "unexpected snapshot link")
            if not file.is_dir():
                paths.append(file)
        case = json.loads(read(folder / "case.json"))
        check(folder.name == case["id"] and re.fullmatch(r"r-[0-9a-f]{12}", case["id"]),
              "non-uniform case identifier")
        check(re.fullmatch(r"p-[0-9a-f]{12}", case["pair"]) and case["split"] == "holdout",
              "incorrect family reference")
        groups[case["pair"]].append(case)
    for file in paths:
        digest.update(file.relative_to(ROOT).as_posix().encode() + b"\x00")
        digest.update(read(file).encode() + b"\x00")
    check(digest.hexdigest() == FINGERPRINT, "snapshot, label or oracle changed")
    spec = importlib.util.spec_from_file_location("ledger_contracts", ROOT / ".checks/contracts.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    references = json.loads(read(ROOT / ".references.json"))
    check(module.CONTRACTS.keys() == references.keys(), "missing contract table")
    check(len(groups) == len(references) == 8 and set(groups) == {r["pair"] for r in references.values()},
          "unexpected family count")
    check(sum(bool(twins[0]["expected"]) for twins in groups.values()) == 4,
          "imbalanced alphabetical position")
    return groups, references, module.CONTRACTS


def source(case, state):
    directory = ROOT / case["id"] / state
    return {path.relative_to(directory).as_posix(): read(path)
            for path in sorted(directory.rglob("*")) if path.is_file()}


def changed(left, right):
    return {path for path in left.keys() | right.keys() if left.get(path) != right.get(path)}


def touched(before, after, line):
    diff = difflib.SequenceMatcher(None, before.splitlines(), after.splitlines(), autojunk=False)
    return any(kind in ("replace", "insert") and offset < line <= end
               for kind, _, _, offset, end in diff.get_opcodes())


def inspect(twins, reference):
    check(len(twins) == 2, "missing twin")
    control, regression = sorted(twins, key=lambda case: len(case["expected"]))
    check(all(control[k] == regression[k] for k in ("language", "suite", "title", "split", "pair")),
          "mismatched project metadata")
    labels = regression["expected"]
    check(not control["expected"] and len(labels) in (1, 2), "unbalanced labels")
    check(len({e["path"] for e in labels}) == len({e["category"] for e in labels}) == len(labels),
          "expected distinct reference sites")
    bases = [source(case, "base") for case in (control, regression)]
    clean, affected = [source(case, "head") for case in (control, regression)]
    check(bases[0] == bases[1] and bases[0].keys() == clean.keys() == affected.keys(),
          "twins must share the complete base and file set")
    modified = changed(bases[0], clean)
    check(len(modified) in (2, 3) and modified == changed(bases[0], affected),
          "both refactors must edit the same two or three files")
    check("PRODUCT.md" in clean and "PRODUCT.md" not in modified, "public contract changed")
    check(changed(clean, affected) == {item["path"] for item in labels},
          "unexpected head difference")
    for entry, examples in zip(labels, reference["checks"], strict=True):
        path, line = entry["path"], entry["start"]
        before, after = clean[path].splitlines(), affected[path].splitlines()
        delta = [i for i, (a, b) in enumerate(zip(before, after, strict=True), 1) if a != b]
        check(delta == [line] == [entry["end"]], "unlocalized change")
        check(all(touched(bases[0][path], head[path], line) for head in (clean, affected)),
              "reference misses a modified line")
        check(after[line-1].strip() and not after[line-1].lstrip().startswith(("#", "//")),
              "reference must identify code")
        match = re.compile(entry["pattern"]).search
        negatives = examples["no"] + [other["description"] for other in labels if other != entry]
        check(all(match(s) for s in examples["yes"] + [entry["description"]]), "matcher misses reference")
        check(not any(match(s) for s in negatives), "matcher accepts unrelated note")

    # Each independent decision occupies its own file. A hybrid keeps exactly
    # one changed executable line from the affected twin, leaving all other
    # decisions as in the control. These variants exist only in memory.
    versions = [(0, b) for b in bases]
    for mask in range(1 << len(labels)):
        files = dict(clean)
        for bit, entry in enumerate(labels):
            if mask & (1 << bit):
                files[entry["path"]] = affected[entry["path"]]
        versions.append((mask, files))
    check(versions[-1][1] == affected, "full combination lost a change")
    return control["language"], versions, len(labels)


def run(language, files, data, home):
    adapter, body, command = ADAPTERS[language]
    check(adapter not in files, "unexpected adapter collision")
    env = {
        "HOME": str(home), "PATH": os.environ["PATH"], "TZ": "UTC",
        "GOTOOLCHAIN": "local", "GOENV": "off", "GOWORK": "off", "GOFLAGS": "-mod=readonly",
        "CGO_ENABLED": "0", "GOPROXY": "off", "GOSUMDB": "off",
    }
    with tempfile.TemporaryDirectory(dir=home) as tmp:
        for relative, source_text in (files | {adapter: body}).items():
            dest = Path(tmp) / relative
            dest.parent.mkdir(parents=True, exist_ok=True)
            dest.write_bytes(source_text.encode("utf-8"))
        result = subprocess.run(command, input=data, cwd=tmp, env=env, text=True,
                                timeout=120, capture_output=True)
    check(result.returncode == 0, f"{language} public adapter failed\n{result.stderr[:500]}")
    return canonical(json.loads(result.stdout))


def verify_group(twins, reference, contract, home):
    language, versions, labels = inspect(twins, reference)
    examples, grid, rule = contract
    direct = list(examples())
    inputs = [request for request, _ in direct] + list(grid())
    check(len(direct) >= 3 and len(inputs) > len(direct), "missing independent examples")
    expected = [[rule(request, mask) for request in inputs] for mask in range(1 << labels)]
    for index, (_, hand_answer) in enumerate(direct):
        check(canonical(expected[0][index]) == canonical(hand_answer), "reference disagrees with example")

    witnesses = neutral = joint = 0
    isolated = [0] * labels
    for row in zip(*expected, strict=True):
        normal, full = row[0], row[-1]
        witnesses += int(normal != full)
        neutral += int(all(value == normal for value in row))
        singles = [row[1 << bit] for bit in range(labels)]
        for i, value in enumerate(singles):
            if value == full != normal and all(other == normal for j, other in enumerate(singles) if i != j):
                isolated[i] += 1
        if labels == 2 and len({canonical(value) for value in row}) == 4:
            joint += 1
    check(min(isolated) >= 2 and neutral >= 2, "each diagnosis needs isolated evidence and unaffected controls")
    check(labels == 1 or joint > 0, "two-site change lacks a fully distinguishing input")

    payload = canonical(inputs)
    serialized = [canonical(answers) for answers in expected]
    for mask, files in versions:
        result = run(language, files, payload, home)
        check(result == serialized[mask], "public result deviated from the exact reference")
    return (labels, len(direct), len(inputs)-len(direct), witnesses, neutral, joint,
            sum(isolated), len(versions), len(inputs) * len(versions))


def main():
    groups, references, contracts = load()
    with tempfile.TemporaryDirectory(prefix=".verification-", dir=ROOT) as scratch:
        rows = [verify_group(groups[ref["pair"]], ref, contracts[name], Path(scratch))
                for name, ref in references.items()]
    labels, direct, grid, affected, neutral, joint, isolated, versions, calls = map(sum, zip(*rows))
    check((len(rows), labels, direct, grid, versions) == (8, 11, 38, 36461, 38),
          "reference coverage changed")
    print(f"Verified {len(rows)} pairs, {2 * len(rows)} PRs and {labels} reference sites.")
    print(f"{direct} explicit examples and {grid:,} grid cases across "
          f"{4 * len(rows)} saved and {versions - 4 * len(rows)} intermediate snapshots.")
    print(f"{affected:,} requests distinguish the affected head from the control, "
          f"{neutral:,} agree across all combinations.")
    print(f"{isolated:,} single-site witnesses, {joint:,} fully distinguishing joint witnesses.")
    print(f"{calls:,} calls to public entry points.")


if __name__ == "__main__":
    main()
