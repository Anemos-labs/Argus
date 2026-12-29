"""Run trusted, local reference checks on all pinned snapshots. No model is used."""
import json
import os
import re
import subprocess
import sys
import tempfile
from collections import defaultdict
from pathlib import Path

sys.dont_write_bytecode = True
from generate import HERE, PIN, case_hash

RULES = HERE / ".checks"


def require(condition, message):
    if not condition:
        raise ValueError(message)


def local_go(module):
    # Resolve the already-installed Go toolchain even when PATH names an older
    # Go launcher. The benchmark itself never downloads tools or packages.
    env = {"PATH": os.environ["PATH"], "HOME": str(Path.home()), "GOENV": "off",
           "GOWORK": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local"}
    root, cache, system, arch = subprocess.check_output(
        ["go", "env", "GOROOT", "GOMODCACHE", "GOOS", "GOARCH"],
        cwd=module, env=env, text=True).splitlines()
    version = (module / "go.mod").read_text(encoding="utf8").split()[-1]
    executable = "go.exe" if system == "windows" else "go"
    cached = Path(cache) / "golang.org" / f"toolchain@v0.0.1-go{version}.{system}-{arch}"
    candidate = cached / "bin" / executable
    return str(candidate if candidate.is_file() else Path(root) / "bin" / executable)


def snapshot(case, digest):
    require(re.fullmatch("[a-z0-9-]+", case), "invalid case name")
    folder = HERE / case
    require(folder.is_dir() and not folder.is_symlink(), f"invalid case folder {case}")
    files = {}
    for p in sorted(folder.rglob("*")):
        require(not p.is_symlink(), f"unexpected symlink in {case}")
        if p.is_dir():
            continue
        require(p.is_file(), f"expected a regular file in {case}")
        files[p.relative_to(folder).as_posix()] = p.read_bytes().decode("utf8")
    require(case_hash(files) == digest, f"case drift for {case}")
    return files


def run(pair, files, prefix, go, home):
    require(re.fullmatch("[a-z0-9-]+", pair), "invalid pair name")
    body = (RULES / (pair + "_test.go")).read_text(encoding="utf8")
    package = re.match(r"package ([a-z]+)\n", body).group(1)
    shared = (RULES / "reference.go").read_text(encoding="utf8")
    shared = shared.replace("package reference", "package " + package, 1)
    env = {"PATH": os.environ["PATH"], "HOME": str(home), "GOENV": "off", "CGO_ENABLED": "0",
           "GOWORK": "off", "GOPROXY": "off", "GOSUMDB": "off", "GOTOOLCHAIN": "local"}
    with tempfile.TemporaryDirectory() as scratch:
        root = Path(scratch)
        for name, text in files.items():
            if name.startswith(prefix):
                dest = root / name.removeprefix(prefix)
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_text(text, encoding="utf8")
        target = root / "internal" / package
        (target / "reference_test.go").write_text(shared, encoding="utf8")
        (target / "examples_test.go").write_text(body, encoding="utf8")
        p = subprocess.run([go, "test", "-count=1", "-v", "-timeout=30s", "./..."],
                           cwd=root, env=env, capture_output=True, text=True, timeout=120)
        require(p.returncode == 0, f"{pair}/{prefix} tests failed\n{(p.stdout + p.stderr)[:2000]}")
        rows = re.findall(r"^ARGUS_CHECKS (\d+) (\d+) (\d+)$", p.stdout, re.M)
        require(len(rows) == 1, f"expected one reference result for {pair}")
        return tuple(map(int, rows[0]))


def main():
    manifest = json.loads((HERE / "provenance.json").read_text(encoding="utf8"))
    require(manifest["commit"] == PIN, "wrong source revision")
    grouped = defaultdict(list)
    for case, digest in manifest["cases"].items():
        files = snapshot(case, digest)
        meta = json.loads(files["case.json"])
        grouped[meta["pair"]].append((case, files, bool(meta["expected"])))
    require(len(grouped) == 6, "incomplete family set")
    total = witnesses = 0
    with tempfile.TemporaryDirectory() as home:
        for pair, cases in sorted(grouped.items()):
            require(len(cases) == 2 and sum(c[2] for c in cases) == 1, f"incomplete pair {pair}")
            go = local_go(HERE / cases[0][0] / "base")
            prior = None
            for case, files, affected in cases:
                for side in ("base/", "head/"):
                    n, exposed, actual = run(pair, files, side, go, home)
                    require(0 < exposed < n, f"missing positive or negative checks for {pair}")
                    require(prior in (None, (n, exposed)), f"input count changed for {pair}")
                    prior = n, exposed
                    want = exposed if affected and side == "head/" else 0
                    require(actual == want, f"{case}/{side} got {actual} different results, expected {want}")
            print(f"{pair:12} {prior[0]:3} checks, {prior[1]:3} witnesses")
            total += prior[0]
            witnesses += prior[1]
    print(f"Ran {total} family-specific checks on four snapshots each ({4 * total} executions), "
          f"including {witnesses} witnesses across six seeded regressions.")


if __name__ == "__main__":
    main()
