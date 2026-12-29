"""Build and verify a separate development corpus with longer import paths.

Run only from a trusted checkout. Both the original and transformed examples
run locally against the reference tests before the new corpus is written.
"""

import argparse
import json
import shutil
import sys
import tempfile
from pathlib import Path

# A __pycache__ directory beside the case directories looks like an extra case.
sys.dont_write_bytecode = True
import verify

MAX_HOPS = 24
MAX_DISTRACTORS = 64


def panel(index):
    # Interleave the two kinds of files under the same names. Keep the first
    # 24 names for the real path so changing distractor count leaves it fixed.
    return f"panel{(37 * index + 11) % 97:02d}"


def module(pair, name, successor):
    """Return a forwarding module, or a separate gallery helper at a dead end."""
    if pair == "cabinet":
        dependency = f'const next = require("./{successor}");\n\n' if successor else ""
        body = "next.catalog(rows)" if successor else "rows.map(row => row.label)"
        return Path(name + ".js"), (
            f'"use strict";\n\n{dependency}function catalog(rows) {{\n'
            f'  return {body};\n}}\n\nmodule.exports = {{ catalog }};\n'
        ).encode()
    if pair == "mosaic":
        dependency = f"from parts.{successor} import tiles as render\n\n\n" if successor else ""
        body = "render(pattern, count)" if successor else "list(pattern) * count"
        return Path("parts", name + ".py"), (
            f"{dependency}def tiles(pattern, count):\n    return {body}\n"
        ).encode()
    if pair == "ink":
        dependency = f'import "example.invalid/ink/{successor}"\n\n' if successor else ""
        body = f"{successor}.ForWall(fields)" if successor else 'delete(fields, "border")'
        return Path(name, "layout.go"), (
            f"package {name}\n\n{dependency}func ForWall(fields map[string]string) {{\n"
            f"\t{body}\n}}\n"
        ).encode()
    raise ValueError(f"unsupported pair {pair}")


def extend(pair, files, hops, distractors):
    """Modify only unchanged context, leaving the reviewed file byte-identical."""
    def insert(path, contents):
        verify.require(path not in files, f"{path} already exists")
        files[path] = contents
        return path.as_posix()

    def replace(path, before, after):
        key = Path(path)
        verify.require(files[key].count(before) == 1, f"changed context in {path}")
        files[key] = files[key].replace(before, after)

    steps = [panel(i) for i in range(hops)]
    if pair == "ink":
        # Follow calls from the changed preview to the code that edits the map.
        chain = ["preview/prepare.go", "layout/layout.go"]
        if steps:
            original = files[Path("layout/layout.go")]
            _, files[Path("layout/layout.go")] = module(pair, "layout", steps[0])
            for here, following in zip(steps, steps[1:]):
                chain.append(insert(*module(pair, here, following)))
            package = f"package {steps[-1]}".encode()
            chain.append(insert(Path(steps[-1], "layout.go"),
                                original.replace(b"package layout", package)))
    else:
        # The caller supplies the important context. Walk imports in reverse
        # from the changed catalog or display module to find that caller.
        if pair == "cabinet":
            start, end, last = "route.js", "catalog.js", "catalog"
            if steps:
                replace(start, b'("./catalog")', f'("./{steps[0]}")'.encode())
        elif pair == "mosaic":
            start, end, last = "mosaic.py", "parts/display.py", "display"
            if steps:
                replace(start, b"from parts.display ", f"from parts.{steps[0]} ".encode())
        else:
            raise ValueError(f"unsupported pair {pair}")
        chain = [start]
        for here, following in zip(steps, steps[1:] + [last]):
            chain.append(insert(*module(pair, here, following)))
        chain.append(end)

    # Unreachable groups of up to four files deliberately use the same symbols.
    side = []
    for i in range(distractors):
        following = panel(MAX_HOPS + i + 1) if i % 4 != 3 and i + 1 < distractors else None
        side.append(insert(*module(pair, panel(MAX_HOPS + i), following)))
    return {"importChain": chain, "unrelated": side}


def generate(root, home, hops, distractors):
    groups = verify.inventory()
    paths = {}
    for pair in ("cabinet", "ink", "mosaic"):
        cases = groups[pair]
        verify.require(all(c["split"] == "dev" and c["suite"] == "context" for c in cases),
                       f"{pair} is no longer a development context pair")
        reference = verify.check_pair(pair, cases, home, quiet=True)
        reviewed = {Path(e["path"]) for case in cases for e in case["expected"]}
        shared = None
        for case in cases:
            source, target = verify.ROOT / case["id"], root / case["id"]
            target.mkdir()
            shutil.copyfile(source / "case.json", target / "case.json")
            for state in ("base", "head"):
                files = verify.snapshot(source / state)
                original = {p: files[p] for p in reviewed}
                path = extend(pair, files, hops, distractors)
                verify.require(paths.setdefault(pair, path) == path, f"{pair} graph drifted")
                verify.require(all(files[p] == original[p] for p in reviewed),
                               f"{pair} transformation altered a reviewed file")
                context = {p: data for p, data in files.items() if p not in reviewed}
                if shared is None:
                    shared = context
                verify.require(context == shared, f"{pair} context differs between snapshots")
                for name, data in files.items():
                    dst = target / state / name
                    dst.parent.mkdir(parents=True, exist_ok=True)
                    dst.write_bytes(data)
        actual = verify.check_pair(pair, cases, home, root)
        verify.require(actual == reference, f"{pair} reference counts changed")
    metadata = {"addedHops": hops, "distractors": distractors, "pairs": paths}
    (root / "stress.json").write_text(json.dumps(metadata, indent=2) + "\n", encoding="utf8")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path, help="a new directory outside the core corpus")
    parser.add_argument("--hops", type=int, default=3, help="extra imports per chain (0 to 24)")
    parser.add_argument("--distractors", type=int, default=24, help="unrelated modules (0 to 64)")
    args = parser.parse_args()
    if not 0 <= args.hops <= MAX_HOPS or not 0 <= args.distractors <= MAX_DISTRACTORS:
        parser.error("use 0 to 24 hops and 0 to 64 distractors")
    output = args.output
    if output.exists() or output.is_symlink() or not output.parent.is_dir():
        parser.error("choose a new directory inside an existing parent")
    if output.resolve().is_relative_to(verify.ROOT):
        parser.error("choose a destination outside benchmarks/fixtures")
    with tempfile.TemporaryDirectory() as root, tempfile.TemporaryDirectory() as home:
        generate(Path(root), Path(home), args.hops, args.distractors)
        shutil.copytree(root, output)
    print(f"Verified 6 cases with {args.hops} extra imports and "
          f"{args.distractors} unrelated modules per snapshot in {output}")


if __name__ == "__main__":
    main()
