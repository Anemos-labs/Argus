"""Paired reviews on frozen public ReviewBench and SWE-PRBench samples."""

import argparse
import collections
import hashlib
import json
import os
from pathlib import Path
import re
import runpy
import statistics
import subprocess
import sys
import tempfile

REVISION = "5ad59ee61bcf2030fe0318090d27d31cd2d466d4"
SWE = runpy.run_path(str(Path(__file__).with_name("swe.py")))
SUITE = json.loads(Path(__file__).with_name("cases.json").read_text(encoding="utf-8"))
CATEGORIES = {"correctness", "reliability", "performance", "accessibility"}
SCOPES = {"introduced-by-pr", "exacerbated-by-pr"}


def require(valid, message):
    if not valid:
        raise ValueError(message)


def git(root, *args):
    # No inherited Git, SSH, proxy, prompt, credential or template settings.
    env = {"PATH": os.environ["PATH"], "HOME": str(root),
           "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
           "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "https",
           "GIT_ATTR_NOSYSTEM": "1", "GIT_NO_REPLACE_OBJECTS": "1"}
    return subprocess.run(
        ["git", "-c", "core.hooksPath=" + os.devnull, "-c", "http.followRedirects=false",
         "-c", "fetch.fsckObjects=true", *args], check=True, timeout=240,
        cwd=root, env=env, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    ).stdout


def mirror(root, repository, *commits):
    parts = repository.split("/")
    require(len(parts) == 2 and all(re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]*", p) for p in parts)
            and all(re.fullmatch("[a-f0-9]{40}", v) for v in commits), "Invalid mirror")
    require(commits and not root.exists(), "Expected a new mirror")
    root.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    # If a fetch is interrupted, a retry must not pick up a partial mirror.
    with tempfile.TemporaryDirectory(dir=root.parent) as temp:
        stage = Path(temp) / "objects"
        stage.mkdir(mode=0o700)
        git(stage, "init", "-qb", "main", "--template=")
        git(stage, "fetch", "-q", "--no-recurse-submodules", "--no-tags", "--depth=1",
            "--no-write-fetch-head", f"https://github.com/{repository}.git", *commits)
        # Only Git objects. Never materialize, import, build or execute a PR file.
        git(stage, "update-ref", "--no-deref", "HEAD", commits[-1])
        for commit in commits:
            require(git(stage, "cat-file", "-t", commit) == b"commit\n", "Missing snapshot")
        stage.rename(root)


def load_cases(work, split):
    if split == "swe":
        return SWE["load_cases"](work)
    wanted = SUITE[split]
    manifest = json.loads(git(work / "corpus", "show", REVISION + ":corpus/manifest.json"))
    cases = {}
    for row in manifest:
        key = f"{row['nwo'].replace('/', '_')}_{row['pr_number']}-{row['head'][:8]}"
        if key in wanted:
            require(key not in cases, "Duplicate task")
            cases[key] = {k: row[k] for k in ("base", "head", "nwo")}
    require(len(cases) == len(wanted), "Missing task")
    return {k: cases[k] for k in wanted}


def verify_snapshot(repo, task):
    require(git(repo, "rev-parse", "HEAD").strip().decode() == task["head"], "Wrong snapshot")
    git(repo, "cat-file", "-e", task["base"] + "^{commit}")
    if "edits" in task:
        patch = git(repo, "diff", "--no-ext-diff", "--no-textconv", "-M", "--full-index",
                    "--no-color", task["base"], task["head"])
        SWE["verify_delta"](task, patch)


def prepare(work, split):
    if split == "swe":
        cases = SWE["load_cases"](work, download=True)
        SWE["references"](work, cases, download=True)
    else:
        if not (work / "corpus").exists():
            mirror(work / "corpus", "review-bench/ReviewBench", REVISION)
        cases = load_cases(work, split)
    for key, task in cases.items():
        repo = work / "mirrors" / key
        name = task["nwo"]
        if split != "swe":
            name = "review-bench/" + name.replace("/", "_")
        if not repo.exists():
            mirror(repo, name, task["base"], task["head"])
        verify_snapshot(repo, task)
        print("Prepared", key)


def save(path, data):
    # Refuse to silently mix fresh and stale trials.
    with path.open("x", encoding="utf-8") as output:
        json.dump(data, output, ensure_ascii=True, allow_nan=False, indent=2)
        output.write("\n")


def schedule(cases, name, context):
    arms = [(name, context)]
    if context == "paired":
        arms = [(label(name + "-" + c), c) for c in ("diff", "repository")]
    for index, key in enumerate(cases):
        for arm, mode in (reversed(arms) if index % 2 else arms):
            yield key, arm, mode


def run(args, cases):
    require(not args.live or args.models, "Supply the model ID for a live run")
    jobs = list(schedule(cases, args.name, args.context))
    root = args.work / "results" / args.split
    for key, task in cases.items():
        verify_snapshot(args.work / "mirrors" / key, task)
    require(not any((root / arm).exists() for _, arm, _ in jobs), "Run name already exists")
    for arm in sorted({name for _, name, _ in jobs}):
        (root / arm).mkdir(mode=0o700, parents=True)
    for key, arm, context in jobs:
        task = cases[key]
        cmd = [str(args.binary.resolve()), "-repo", str(args.work / "mirrors" / key),
               "-base", task["base"], "-head", task["head"], "-context", context,
               "-depth", args.depth, "-team", str(args.team), "-models", args.models]
        if args.live:
            cmd += ["-live", "-claims"]
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stdin=subprocess.DEVNULL,
                              timeout=660, check=False)
        require(proc.stdout, "Trial returned no result")
        trial = json.loads(proc.stdout)
        save(root / arm / (key + ".json"), trial)
        print(arm, key, trial["status"], flush=True)
        require(proc.returncode == 0, "Trial failed. Results retained in this directory")


# The scorer runs only after the trials. Keep labels and explanations
# outside the mirror, worker inputs, command lines and aggregate report.
def references(work, cases):
    refs = {}
    for key in cases:
        data = json.loads(git(work / "corpus", "show", REVISION + ":golden/" + key + ".json"))
        require(data["pr_key"] == key, "Wrong reference")
        refs[key] = {str(i): f for i, f in enumerate(data["findings"])
                     if f["scope"] in SCOPES and f["category"] in CATEGORIES}
    return refs


def trials(directory, cases):
    require({p.name for p in directory.iterdir()} == {k + ".json" for k in cases},
            "Expected exactly one live result for every case")
    profile = None
    results = {}
    for key, task in cases.items():
        t = json.loads((directory / (key + ".json")).read_bytes())
        identity = [t[k] for k in ("protocol", "models", "context", "depth", "team")]
        require(identity[0] == "argus-replay/v1" and identity[1] and profile in (None, identity),
                "Incompatible protocol or mixed configurations")
        profile = identity
        require((t["base"], t["head"]) == (task["base"], task["head"]), "Mismatched commits")
        require(t["status"] in ("complete", "partial", "failed"), "Expected live results")
        require(all(type(t[k]) is int and t[k] >= 0
                    for k in ("confirmed", "unconfirmed", "withheld", "inputTokens",
                              "outputTokens", "providerTurns", "cutoffs", "durationMs")),
                "Invalid trial counters")
        if t["status"] == "complete":
            c = t["coverage"]
            require(c["paths"] > 0 and c["verified"] == c["paths"] and not c.get("stop"),
                    "Incomplete coverage")
        claims = t.get("claims", [])
        require(all(type(c["confirmed"]) is bool for c in claims) and
                len(claims) + t["withheld"] == t["confirmed"] + t["unconfirmed"] and
                0 <= t["confirmed"] - sum(c["confirmed"] for c in claims) <= t["withheld"],
                "Incomplete claims export")
        results[key] = t
    return results


def candidate(key, claim):
    # No model, arm, vote count, rank or status reaches the matching sheet.
    item = {k: claim[k] for k in ("file", "line", "title", "claim")}
    raw = json.dumps([key, item], sort_keys=True).encode()
    return hashlib.sha256(raw).hexdigest(), item


def blind(runs, refs, *, human=False):
    rows = {}
    for trials_by_case in runs.values():
        for key, trial in trials_by_case.items():
            for claim in trial.get("claims", []):
                name, item = candidate(key, claim)
                # ReviewBench requires the same file. SWE-PRBench allows
                # the same functional area, even across a file boundary.
                if human:
                    options = refs[key]
                else:
                    options = {n: {k: ref[k] for k in ("start_line", "end_line", "message")}
                               for n, ref in refs[key].items() if ref["file"] == item["file"]}
                rows[name] = {"case": key, "issue": item, "compare": options,
                              "matches": None if options else []}
    return dict(sorted(rows.items()))


def decisions(rows, sheet):
    require(rows.keys() == sheet.keys(), "Matching sheet belongs to a different run")
    result = {}
    for name, row in rows.items():
        edited = dict(sheet[name])
        answers = edited.pop("matches")
        original = dict(row)
        del original["matches"]
        require(edited == original and isinstance(answers, list)
                and all(isinstance(n, str) and n in row["compare"] for n in answers)
                and len(set(answers)) == len(answers), "Unjudged, modified or invalid match")
        result[name] = set(answers)
    return result


def summarize(results, refs, matches, confirmed_only, *, human=False):
    counts = collections.Counter(complete=0, partial=0, failed=0, supported=0,
                                 matchesRejected=0, unmatched=0)
    durations = []
    for key, trial in results.items():
        counts[trial["status"]] += 1
        for metric in ("paths", "verified"):
            counts[metric] += trial.get("coverage", {}).get(metric, 0)
        durations.append(trial["durationMs"])
        for metric in ("inputTokens", "outputTokens", "providerTurns", "cutoffs"):
            counts[metric] += trial[metric]
        if human:
            eligible = set(refs[key])
            counts["humanComments"] += len(eligible)
        else:
            eligible = {n for n, r in refs[key].items() if r["tp_fp"] == "tp"}
            beyond = {n for n in eligible if refs[key][n]["context_required"] != "diff-only"}
            counts["target"] += len(eligible)
            counts["beyondDiff"] += len(beyond)
        covered = set()
        claims = trial.get("claims", [])
        exported = 0
        for c in claims:
            if confirmed_only and not c["confirmed"]:
                continue
            exported += 1
            chosen = matches[candidate(key, c)[0]]
            hits = chosen & eligible
            if hits:
                counts["supported"] += 1
                covered.update(hits)
            elif chosen:
                counts["matchesRejected"] += 1
            else:
                counts["unmatched"] += 1
        total = trial["confirmed"] + (0 if confirmed_only else trial["unconfirmed"])
        counts["reported"] += total
        counts["withheld"] += total - exported
        if human:
            counts["matchedComments"] += len(covered)
            counts["prsWithMatches"] += int(bool(covered))
        else:
            counts["found"] += len(covered)
            counts["foundBeyondDiff"] += len(covered & beyond)
    if human:
        del counts["matchesRejected"]
        counts["reportsMatchingHumans"] = counts.pop("supported")
    counts["medianMs"] = statistics.median(durations)
    return counts


def label(value):
    require(re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,39}", value), "Invalid run name")
    return value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("work", type=Path, help="private workspace outside the source tree")
    parser.add_argument("--split", choices=(*SUITE, "swe"), default="dev")
    actions = parser.add_subparsers(dest="action", required=True)
    actions.add_parser("prepare", help="download pinned public mirrors without checking out code")
    review = actions.add_parser("run", help="plan offline or opt in to a live trial")
    review.add_argument("name", type=label)
    review.add_argument("--binary", type=Path, required=True)
    review.add_argument("--models", default="")
    review.add_argument("--context", choices=("diff", "repository", "paired"), default="repository")
    review.add_argument("--team", type=int, default=32)
    review.add_argument("--depth", choices=("standard", "deep"), default="deep")
    review.add_argument("--live", action="store_true", help="send evidence and save claims locally")
    for action in ("blind", "score"):
        command = actions.add_parser(action)
        command.add_argument("sheet", type=Path)
        command.add_argument("names", nargs="+", type=label)
    args = parser.parse_args()
    os.umask(0o077)
    args.work = args.work.absolute()
    if args.action == "prepare":
        prepare(args.work, args.split)
        return
    cases = load_cases(args.work, args.split)
    if args.action == "run":
        run(args, cases)
        return
    require(len(set(args.names)) == len(args.names), "Duplicate run name")
    human = args.split == "swe"
    refs = SWE["references"](args.work, cases) if human else references(args.work, cases)
    runs = {n: trials(args.work / "results" / args.split / n, cases) for n in args.names}
    rows = blind(runs, refs, human=human)
    if args.action == "blind":
        save(args.sheet, rows)
    else:
        matches = decisions(rows, json.loads(args.sheet.read_bytes()))
        print(json.dumps({name: {scope: summarize(results, refs, matches, scope == "confirmed", human=human)
                                 for scope in ("confirmed", "all")}
                          for name, results in runs.items()}, indent=2, sort_keys=True))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, KeyError, TypeError, subprocess.SubprocessError):
        sys.exit("Study stopped. Check the selected snapshots, settings, result set and judgments.")
