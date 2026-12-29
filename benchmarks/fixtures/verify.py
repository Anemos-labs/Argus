"""Check the synthetic fixtures against independent behavioral oracles.

Run manually on a trusted checkout. The benchmark service never executes these
proofs or includes them in a review. This script runs the fixture code locally.
"""

import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent
PROOFS = ROOT / ".proofs"
COMMANDS = {
    "go": (".go", "oracle/main.go", ["go", "run", "./oracle"]),
    "javascript": (".js", "oracle.js", ["node", "oracle.js"]),
    "python": (".py", "oracle.py", [sys.executable, "-B", "-S", "oracle.py"]),
}


def require(condition, message):
    if not condition:
        raise ValueError(message)


def inventory():
    groups = defaultdict(list)
    for folder in sorted(ROOT.iterdir()):
        if folder.name.startswith(".") or not folder.is_dir():
            continue
        require(not folder.is_symlink(), f"{folder.name} is a symlink")
        manifest = folder / "case.json"
        require(not manifest.is_symlink(), f"invalid manifest in {folder.name}")
        case = json.loads(manifest.read_text(encoding="utf8"))
        require(folder.name == case["id"], f"{folder.name} has the wrong id")
        require(re.fullmatch("[a-z0-9-]+", case["pair"]), f"invalid pair in {folder.name}")
        require(case["split"] in ("dev", "holdout"), f"invalid split in {folder.name}")
        groups[case["pair"]].append(case)
    require(groups, "no fixtures")
    return groups


def snapshot(folder):
    require(folder.is_dir() and not folder.is_symlink(), f"missing snapshot {folder}")
    files = {}
    for path in sorted(folder.rglob("*")):
        require(not path.is_symlink(), f"symlink in {folder}")
        if path.is_dir():
            continue
        require(path.is_file(), f"unexpected file in {folder}")
        files[path.relative_to(folder)] = path.read_bytes()
    return files


def execute(pair, language, files, home):
    extension, target, cmd = COMMANDS[language]
    proof = PROOFS / (pair + extension)
    require(proof.is_file() and not proof.is_symlink(), f"missing proof for {pair}")
    # No inherited tokens, workspace settings, proxy settings or user startup files.
    env = {
        "PATH": os.environ["PATH"],
        "HOME": str(home),
        "GOENV": "off",
        "GOWORK": "off",
        "GOPROXY": "off",
        "GOSUMDB": "off",
        "GOTOOLCHAIN": "local",
        "GOFLAGS": "-mod=readonly",
        "CGO_ENABLED": "0",
    }
    with tempfile.TemporaryDirectory() as scratch:
        repo = Path(scratch)
        for relative, contents in files.items():
            path = repo / relative
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(contents)
        oracle = repo / target
        require(not oracle.exists(), f"proof path collides with source in {pair}")
        oracle.parent.mkdir(exist_ok=True)
        shutil.copyfile(proof, oracle)
        result = subprocess.run(cmd, cwd=repo, env=env, stdin=subprocess.DEVNULL,
                                text=True, capture_output=True, timeout=90)
        require(result.returncode == 0, f"{pair} proof crashed\n{result.stderr[:2000]}")
        return json.loads(result.stdout)


def check_pair(pair, cases, home, root=ROOT, quiet=False):
    require(len(cases) == 2, f"{pair} needs one control and one regression")
    for field in ("language", "suite", "split", "title"):
        require(cases[0][field] == cases[1][field], f"{pair} has mismatched {field}")
    control, regression = sorted(cases, key=lambda case: len(case["expected"]))
    labels = {item["category"] for item in regression["expected"]}
    require(not control["expected"] and labels, f"invalid labels in {pair}")
    require(len(labels) == len(regression["expected"]), f"duplicate categories in {pair}")

    counts = {}
    mismatches = {}
    snapshots = {}
    for case in (control, regression):
        for state in ("base", "head"):
            files = snapshot(root / case["id"] / state)
            snapshots[case["id"], state] = files
            label = f"{pair} {case['id']}/{state}"
            results = execute(pair, case["language"], files, home)
            require(set(results) == labels, f"{label} proof must cover {sorted(labels)}")
            for category, (total, failed) in results.items():
                require(type(total) is int and type(failed) is int and total > 0 and 0 <= failed <= total,
                        f"{label} produced invalid counts for {category}")
                require(total == counts.setdefault(category, total), f"{label} input count changed")
                if case is regression and state == "head":
                    require(failed > 0, f"{label} never violates {category}")
                    mismatches[category] = failed
                else:
                    require(failed == 0, f"{label} violates {category} on {failed}/{total} inputs")
    require(snapshots[control["id"], "base"] == snapshots[regression["id"], "base"],
            f"{pair} starts from different bases")
    for case in cases:
        require(snapshots[case["id"], "base"] != snapshots[case["id"], "head"],
                f"{case['id']} has an empty diff")
    if not quiet:
        details = ", ".join(f"{key} {mismatches[key]}/{counts[key]}" for key in sorted(labels))
        print(f"{pair:10} {control['split']:7} {control['id']:10} clean, {regression['id']:10} {details}")
    return {key: (counts[key], mismatches[key]) for key in labels}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--split", choices=("dev", "holdout", "all"), default="all")
    args = parser.parse_args()
    pairs = labels = 0
    with tempfile.TemporaryDirectory() as home:
        for name, group in sorted(inventory().items()):
            if args.split != "all" and not any(case["split"] == args.split for case in group):
                continue
            labels += len(check_pair(name, group, Path(home)))
            pairs += 1
    require(pairs, "no matching fixtures")
    print(f"Passed {pairs} pairs, {2 * pairs} cases, {4 * pairs} snapshots, "
          f"{labels} independently witnessed regressions.")


if __name__ == "__main__":
    main()
