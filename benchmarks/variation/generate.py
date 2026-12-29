"""Generate and prove development-only variants from a pinned synthetic corpus."""

import argparse
import copy
import difflib
import hashlib
import importlib.util
import json
import os
import re
import stat
import sys
import tempfile
from dataclasses import dataclass
from pathlib import Path

HERE = Path(__file__).resolve().parent
CORE = HERE.parent / "fixtures"
REPO = HERE.parents[1]
PIN = "e171f139983db8aa48704a05e8bcd9d1705978904aa6ccb91759169cd1f9927d"
MODES = ("position", "paths", "both")
OFFSETS = (4, 8, 12, 16, 24, 32, 48, 64)
MAX_SEED = 2**32 - 1
MAX_FILE = 64 * 1024
MAX_BYTES = 1024 * 1024
EXTENSION = {"go": ".go", "javascript": ".js", "python": ".py"}

# Explicit roots exclude all held-out files, including their manifests.
# Each approved snapshot has exactly this file inventory.
SOURCES = {
    "bundle": ("go", ("flint-24", "flint-67"), "bundle.go go.mod"),
    "cabinet": ("javascript", ("coral-42", "coral-89"), "catalog.js package.json route.js tour.js"),
    "diary": ("javascript", ("olive-29", "olive-76"), "diary.js package.json press.js"),
    "ink": ("go", ("moss-19", "moss-28"), "go.mod ink.go layout/layout.go preview/prepare.go"),
    "kite": ("go", ("cedar-31", "cedar-84"), "go.mod schedule.go slot.go"),
    "mosaic": ("python", ("salt-33", "salt-52"),
               "mosaic.py parts/__init__.py parts/capacity.py parts/display.py requirements.txt"),
    "palette": ("python", ("dune-16", "dune-95"), "ranking.py requirements.txt"),
    "postcard": ("python", ("amber-23", "amber-61"), "cards.py requirements.txt wall.py"),
}


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def source_paths():
    yield "verify.py"
    for pair, (language, cases, names) in SOURCES.items():
        yield ".proofs/" + pair + EXTENSION[language]
        for case in cases:
            yield case + "/case.json"
            for state in ("base", "head"):
                for name in names.split():
                    yield f"{case}/{state}/{name}"


def read_file(path):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_size <= MAX_FILE, "expected a bounded regular file")
    with path.open("rb") as src:
        require(os.path.samestat(info, os.fstat(src.fileno())), "file changed during read")
        data = src.read(MAX_FILE + 1)
    require(len(data) == info.st_size and b"\x00" not in data, "invalid fixture content")
    return data


def digest(files):
    result = hashlib.sha256()
    for key, data in sorted(files.items()):
        result.update(key.encode("ascii") + b"\x00" + data + b"\x00")
    return result.hexdigest()


def trusted_inputs():
    # Check the entire data set, including proofs and verifier source, before
    # executing any fixture. Never run code out of a user-selected directory.
    files = {}
    expected = {}
    total = 0
    for name in source_paths():
        path = CORE / name
        for parent in (path, *path.parents):
            if parent == CORE:
                break
            expected.setdefault(parent.parent, set()).add(parent.name)
    for directory, names in sorted(expected.items()):
        require(stat.S_ISDIR(directory.lstat().st_mode), "source directory is missing or linked")
        if directory not in (CORE, CORE / ".proofs"):
            require({p.name for p in directory.iterdir()} == names, "source inventory changed")
    for name in source_paths():
        data = read_file(CORE / name)
        total += len(data)
        require(total <= MAX_BYTES, "source budget exceeded")
        files[name] = data
    require(digest(files) == PIN, "source pin changed, review the fixture and proof before updating it")
    return files


def safe_path(name):
    parts = name.split("/")
    require(len(name) <= 256 and all(re.fullmatch(r"[A-Za-z0-9_][A-Za-z0-9_.-]{0,119}", s)
                                    and s.lower() not in ("agents.md", "claude.md") for s in parts),
            "invalid relative snapshot path")
    return name


def key(seed, pair, axis):
    return hashlib.sha256(f"variation/v1/{seed}/{pair}/{axis}".encode()).hexdigest()


@dataclass(frozen=True)
class Layout:
    root: str
    lines: int
    names: dict

    def path(self, original):
        name = self.names[safe_path(original)]
        return safe_path(self.root + name)


def layouts(seed, mode):
    require(type(seed) is int and 0 <= seed <= MAX_SEED and mode in MODES, "invalid variation request")
    # The schedule is balanced within each seed. Neither labels nor case IDs
    # affect the transformation. The two axes can be exercised separately.
    schedule = sorted(SOURCES, key=lambda pair: key(seed, pair, "position"))
    result = {}
    for pair, shift in zip(schedule, OFFSETS, strict=True):
        language, _, files = SOURCES[pair]
        names = {name: name for name in files.split()}
        root = ""
        if mode != "position":
            token = key(seed, pair, "directory")[:10]
            root = f"components/unit{token}/src/"
            if language == "go":
                # Go loads all regular files in a package. Preserve lexical
                # order, package paths and suffixes. Avoid special build names.
                for i, name in enumerate(sorted(names)):
                    if name.endswith(".go"):
                        names[name] = Path(name).with_name(f"sheet{i:02d}.go").as_posix()
        result[pair] = Layout(root, shift if mode != "paths" else 0, names)
    return result


def matches_hunk(before, after, start, end):
    changes = difflib.SequenceMatcher(None, before.splitlines(), after.splitlines(), autojunk=False)
    return any(kind in ("replace", "insert") and first < end and start <= last
               for kind, _, _, first, last in changes.get_opcodes())


def relocate(case, layout, original, generated):
    updated = copy.deepcopy(case)
    for label in updated["expected"]:
        path, first, last = label["path"], label["start"], label["end"]
        dest = layout.path(path)
        old = original["head"][path]
        require(1 <= first <= last <= len(old.splitlines()), "invalid original reference")
        require(matches_hunk(original["base"][path], old, first, last), "reference outside original diff")
        label.update(path=dest, start=first + layout.lines, end=last + layout.lines)
        head = generated["head"][dest]
        i, j = label["start"], label["end"]
        require(head.splitlines()[i-1:j] == old.splitlines()[first-1:last], "reference text drifted")
        require(matches_hunk(generated["base"][dest], head, i, j), "reference outside transformed diff")
    return updated


def build(inputs, plan):
    output = {}
    for pair, (language, cases, names) in SOURCES.items():
        layout = plan[pair]
        shared = None
        for case_id in cases:
            manifest = case_id + "/case.json"
            case = json.loads(inputs[manifest])
            require((case["id"], case["pair"], case["split"], case["language"]) ==
                    (case_id, pair, "dev", language), "wrong source identity")
            original, generated = {}, {}
            for stage in ("base", "head"):
                prefix = f"{case_id}/{stage}/"
                original[stage] = {}
                generated[stage] = {}
                for path in names.split():
                    data = inputs[prefix + path]
                    dest = layout.path(path)
                    lines = layout.lines if path.endswith(EXTENSION[language]) else 0
                    shifted = b"\n" * lines + data
                    require(len(shifted) <= MAX_FILE, "oversized transformed file")
                    require(prefix + dest not in output, "destination collision")
                    original[stage][path] = data
                    generated[stage][dest] = output[prefix + dest] = shifted
            if shared is None:
                shared = generated["base"]
            require(shared == generated["base"], "twins have different transformed bases")
            require(generated["base"] != generated["head"], "lost patch")
            result = relocate(case, layout, original, generated)
            output[manifest] = (json.dumps(result, indent=2, ensure_ascii=False) + "\n").encode()
    require(sum(map(len, output.values())) <= MAX_BYTES, "output budget exceeded")
    return output


def write_files(root, files):
    for name, data in files.items():
        # The fixed source inventory also includes private proof files.
        if not name.startswith(".proofs/"):
            safe_path(name)
        else:
            safe_path(name.removeprefix(".proofs/"))
        path = root / name
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("xb") as dest:
            dest.write(data)


def projection(staged, inputs, plan, output):
    # Each nested project keeps its own original module root. The core verifier
    # starts the proof there. Copy the exact on-disk files, stripping only the
    # common project directory. A different byte anywhere in the tree fails.
    found = {}
    for path in staged.rglob("*"):
        require(not path.is_symlink(), "linked output is not a valid snapshot")
        if not path.is_dir():
            name = safe_path(path.relative_to(staged).as_posix())
            require(name in output, "unexpected generated file")
            found[name] = read_file(path)
    require(found == output, "incomplete or altered generated tree")
    flat = {}
    for pair, (language, cases, names) in SOURCES.items():
        layout = plan[pair]
        for case_id in cases:
            manifest = case_id + "/case.json"
            flat[manifest] = found[manifest]
            for stage in ("base", "head"):
                prefix = f"{case_id}/{stage}/"
                for path in names.split():
                    changed = found[prefix + layout.path(path)]
                    lines = layout.lines if path.endswith(EXTENSION[language]) else 0
                    require(changed[:lines] == b"\n" * lines and changed[lines:] == inputs[prefix + path],
                            "source changed beyond inert prefix")
                    flat[prefix + layout.names[path]] = changed
    return flat


# The primary verifier and proofs always run unmodified. A second copy of each
# proof also records every public result, using exactly the original input loop.
# This distinguishes two wrong implementations with equal failure counts.
CALLS = {
    "cabinet": "tour(plan, [{room, slot}])",
    "diary": "press(drafts)",
    "mosaic": "next_batch(pattern, limit, placed)",
    "palette": "ranking(votes)",
    "postcard": "wall([first, second], room)",
}
GO_CALLS = {
    "bundle": ("int", "got := bundle.Bundles(count, width)",
               "got := bundle.Bundles(count, width)\nanswers = append(answers, got)"),
    "ink": ("[2]map[string]string", "got := ink.Wall(page)",
            "got := ink.Wall(page)\nanswers = append(answers, [2]map[string]string{got, page})"),
    "kite": ("bool", "if kite.Flying(slot, tick) !=",
             "actual := kite.Flying(slot, tick)\nanswers = append(answers, actual)\nif actual !="),
}


def replace_once(source, before, after):
    require(source.count(before) == 1, "unexpected proof structure")
    return source.replace(before, after)


def trace_probe(pair, language, proof):
    source = proof.decode("utf-8")
    if language == "go":
        kind, before, after = GO_CALLS[pair]
        source = replace_once(source, before, after)
        source = replace_once(source, "import (", 'import (\n"crypto/sha256"\n"encoding/json"')
        source = replace_once(source, "func main() {", "func main() {\nvar answers []" + kind)
        require(source.count("fmt.Printf(") == 1, "unexpected Go summary")
        # Only the digest of the ordered output vector crosses the process
        # boundary. The largest oracle checks more than a million inputs.
        source = source.split("fmt.Printf(")[0] + r'''
data, err := json.Marshal(answers)
if err != nil { panic(err) }
fmt.Printf("[%d,\"%x\"]", len(answers), sha256.Sum256(data))
}
'''
    else:
        call = CALLS[pair]
        source = replace_once(source, call, f"observe({call})")
        if language == "python":
            require(source.count("print(json.dumps(") == 1, "unexpected Python summary")
            source = """answers = []
def observe(value):
    answers.append(value)
    return value

""" + source.split("print(json.dumps(")[0] + "print(json.dumps(answers))\n"
        else:
            source = replace_once(source, '"use strict";', '''"use strict";
const answers = [];
function observe(value) { answers.push(value); return value; }''')
            require(source.count("console.log(") == 1, "unexpected JavaScript summary")
            source = source.split("console.log(")[0] + """
console.log(JSON.stringify(answers, (key, value) =>
  value === undefined ? { absent: true } : value));
"""
    return source.encode()


def trace(checker, pair, cases, root, home, total):
    output = {}
    for case in cases:
        for state in ("base", "head"):
            files = checker.snapshot(root / case["id"] / state)
            answer = checker.execute("trace-" + pair, case["language"], files, home)
            if case["language"] == "go":
                size, fingerprint = answer
                require(size == total and re.fullmatch("[0-9a-f]{64}", fingerprint), "invalid Go trace")
            else:
                require(isinstance(answer, list) and len(answer) == total, "incorrect trace length")
                payload = json.dumps(answer, allow_nan=False, sort_keys=True, separators=(",", ":"))
                fingerprint = hashlib.sha256(payload.encode()).hexdigest()
            output[bool(case["expected"]), state] = fingerprint
    control = output[False, "head"]
    require(control == output[False, "base"] == output[True, "base"], "control behavior drifted")
    require(control != output[True, "head"], "missing behavioral distinction")
    return output


def verify(inputs, flat, scratch):
    core, variant, home = scratch / "core", scratch / "variant", scratch / "home"
    home.mkdir(mode=0o700)
    write_files(core, inputs)
    write_files(variant, flat)
    spec = importlib.util.spec_from_file_location("core_verifier", core / "verify.py")
    checker = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(checker)
    groups = checker.inventory()
    require(groups.keys() == SOURCES.keys(), "missing development pair")
    totals = mismatches = 0
    for pair, originals in sorted(groups.items()):
        language = originals[0]["language"]
        copies = [json.loads(flat[c["id"] + "/case.json"]) for c in originals]
        expected = checker.check_pair(pair, originals, home, quiet=True)
        actual = checker.check_pair(pair, copies, home, root=variant, quiet=True)
        require(expected == actual and len(expected) == 1, "proof totals or mismatch counts changed")
        (total, failed), = expected.values()
        totals += total
        mismatches += failed
        ext = EXTENSION[language]
        data = trace_probe(pair, language, inputs[f".proofs/{pair}{ext}"])
        write_files(core, {f".proofs/trace-{pair}{ext}": data})
        before = trace(checker, pair, originals, core, home, total)
        after = trace(checker, pair, copies, variant, home, total)
        require(before == after, "a public result changed after transformation")
    return totals, mismatches


def destination(path):
    require(".." not in path.parts, "parent traversal is not allowed")
    out = path.absolute()
    require(not out.is_relative_to(REPO), "choose a destination outside the repository")
    require(out.name and out.parent.is_dir(), "choose a new child of an existing directory")
    require(not any(p.is_symlink() for p in out.parents), "destination parent may not be linked")
    require(not out.is_symlink() and not out.exists(), "destination already exists")
    return out


def generate(path, seed, mode):
    out = destination(path)
    plan = layouts(seed, mode)
    inputs = trusted_inputs()
    output = build(inputs, plan)
    with tempfile.TemporaryDirectory(prefix=".variation-", dir=out.parent) as work:
        scratch = Path(work)
        staged = scratch / "corpus"
        staged.mkdir(mode=0o700)
        write_files(staged, output)
        flat = projection(staged, inputs, plan, output)
        totals, failures = verify(inputs, flat, scratch)
        report = {
            "schema": "variation/v1", "seed": seed, "mode": mode,
            "sourceSHA256": PIN, "casesSHA256": digest(output),
            "pairs": len(plan), "referenceInputs": totals, "witnesses": failures,
            "layouts": {name: {"projectRoot": p.root or ".", "leadingLines": p.lines}
                        for name, p in sorted(plan.items())},
        }
        write_files(staged, {"variation.json": (json.dumps(report, indent=2) + "\n").encode()})
        # Publish only the fully checked corpus, on the same filesystem. No
        # input, proof, intermediate adapter or partial result is published.
        staged.rename(destination(out))
    return report


def seed_number(text):
    if not re.fullmatch(r"[0-9]{1,10}", text) or int(text) > MAX_SEED:
        raise argparse.ArgumentTypeError(f"expected a decimal seed from 0 to {MAX_SEED}")
    return int(text)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="a fresh directory outside this checkout")
    parser.add_argument("--seed", type=seed_number, default=271828)
    parser.add_argument("--mode", choices=MODES, default="both")
    args = parser.parse_args()
    report = generate(args.output, args.seed, args.mode)
    print(f"Verified {report['pairs']} pairs, {2 * report['pairs']} PRs, "
          f"{report['referenceInputs']:,} reference inputs and {report['witnesses']:,} witnesses.")
    print(f"Mode {args.mode}, seed {args.seed}, generated cases {report['casesSHA256'][:12]}.")


if __name__ == "__main__":
    main()
