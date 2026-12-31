"""Evaluate Argus on frozen public PRs, human feedback and paired controls."""

import argparse
import collections
import hashlib
import json
import math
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
VERIFIED = runpy.run_path(str(Path(__file__).with_name("verified.py")))
VALIDATION = runpy.run_path(str(Path(__file__).with_name("validation.py")))
REPAIRS = runpy.run_path(str(Path(__file__).with_name("repairs.py")))
EXTERNAL = {"swe": SWE, "verified": VERIFIED, "validation": VALIDATION, "repairs": REPAIRS}
SUITE = json.loads(Path(__file__).with_name("cases.json").read_text(encoding="utf-8"))
CATEGORIES = {"correctness", "reliability", "performance", "accessibility"}
SCOPES = {"introduced-by-pr", "exacerbated-by-pr"}
TIMEOUT_SECONDS, BUDGET_USD = 600, 5


def require(valid, message):
    if not valid:
        raise ValueError(message)


def git(root, *args, payload=b""):
    # No inherited Git, SSH, proxy, prompt, credential or template settings.
    env = {"PATH": os.environ["PATH"], "HOME": str(root),
           "GIT_CONFIG_GLOBAL": os.devnull, "GIT_CONFIG_NOSYSTEM": "1",
           "GIT_TERMINAL_PROMPT": "0", "GIT_ALLOW_PROTOCOL": "https",
           "GIT_ATTR_NOSYSTEM": "1", "GIT_NO_REPLACE_OBJECTS": "1"}
    return subprocess.run(
        ["git", "-c", "core.hooksPath=" + os.devnull, "-c", "http.followRedirects=false",
         "-c", "fetch.fsckObjects=true", *args], check=True, timeout=240,
        cwd=root, env=env, input=payload, stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    ).stdout


def mirror(root, repository, *commits, finish=None):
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
        if finish:
            finish(stage)
        stage.rename(root)


def load_cases(work, split):
    if split in EXTERNAL and split != "swe":
        return EXTERNAL[split]["PINS"]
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
    if "paths" in task:
        stats = git(repo, "diff", "--no-ext-diff", "--no-textconv", "--no-renames",
                    "--numstat", "-z", task["base"], task["head"])
        VERIFIED["verify_delta"](task, stats)
    if "edits" in task:
        patch = git(repo, "diff", "--no-ext-diff", "--no-textconv", "-M", "--full-index",
                    "--no-color", task["base"], task["head"])
        SWE["verify_delta"](task, patch)


def prepare(work, split):
    if split in EXTERNAL:
        cases = SWE["load_cases"](work, download=True) if split == "swe" else load_cases(work, split)
        refs = EXTERNAL[split]["references"](work, cases, download=True)
    else:
        if not (work / "corpus").exists():
            mirror(work / "corpus", "review-bench/ReviewBench", REVISION)
        cases = load_cases(work, split)
    for key, task in cases.items():
        repo = work / "mirrors" / key
        name = task["nwo"]
        if split not in EXTERNAL:
            name = "review-bench/" + name.replace("/", "_")
        if not repo.exists():
            if split == "repairs":
                REPAIRS["prepare"](repo, task, refs[key], git, mirror, verify_snapshot)
            else:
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


def fingerprint(path):
    h = hashlib.sha256()
    with path.open("rb") as binary:
        for block in iter(lambda: binary.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def pending(args, root, cases, jobs):
    """Continue an interrupted live study without changing the paired order."""
    require(args.live, "Resume needs the original live settings")
    expected = dict(protocol="argus-replay/v2", models=args.models.split(","),
                    team=args.team, depth=args.depth, claimsEnabled=True,
                    timeoutNs=TIMEOUT_SECONDS * 1_000_000_000, budgetUsd=BUDGET_USD,
                    binarySha256=fingerprint(args.binary),
                    workerSha256=fingerprint(Path("/usr/local/bin/sleipnir")))
    completed = set()
    # Check all arms before making a single new provider request. Completed
    # failures stay in the denominator just like partial or clean reviews.
    for arm, mode in {name: ctx for _, name, ctx in jobs}.items():
        folder = root / arm
        require(folder.is_dir() and not folder.is_symlink(), "Expected an existing run")
        done = {key: task for key, task in cases.items() if (folder / (key + ".json")).is_file()}
        require(all(not p.is_symlink() for p in folder.iterdir()), "Expected local results")
        for key, trial in trials(folder, done).items():
            require(identity(trial) == dict(expected, context=mode), "Run settings changed")
            completed.add((key, arm))
    return [job for job in jobs if job[:2] not in completed]


def run(args, cases):
    require(not args.live or args.models, "Supply the model ID for a live run")
    jobs = list(schedule(cases, args.name, args.context))
    root = args.work / "results" / args.split
    for key, task in cases.items():
        verify_snapshot(args.work / "mirrors" / key, task)
    if args.resume:
        jobs = pending(args, root, cases, jobs)
        print("Remaining trials", len(jobs), flush=True)
    else:
        require(not any((root / arm).exists() for _, arm, _ in jobs), "Run name already exists")
        for arm in sorted({name for _, name, _ in jobs}):
            (root / arm).mkdir(mode=0o700, parents=True)
    for key, arm, context in jobs:
        task = cases[key]
        cmd = [str(args.binary.resolve()), "-repo", str(args.work / "mirrors" / key),
               "-base", task["base"], "-head", task["head"], "-context", context,
               "-depth", args.depth, "-team", str(args.team), "-models", args.models,
               "-timeout", f"{TIMEOUT_SECONDS}s", "-budget-usd", str(BUDGET_USD)]
        if args.live:
            cmd += ["-live", "-claims"]
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stdin=subprocess.DEVNULL,
                              timeout=TIMEOUT_SECONDS + 60, check=False)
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


SETTINGS = ("protocol", "models", "context", "depth", "team")
BINARIES = ("binarySha256", "workerSha256")
BUILD_SETTINGS = BINARIES + ("timeoutNs", "budgetUsd", "claimsEnabled")


def identity(t):
    require(t["models"] and t["protocol"] in ("argus-replay/v1", "argus-replay/v2"),
            "Incompatible protocol or missing model")
    if t["protocol"] == "argus-replay/v1":
        require(not any(k in t for k in BUILD_SETTINGS), "Unexpected build settings")
        return {k: t[k] for k in SETTINGS}
    require(all(k in t for k in BUILD_SETTINGS) and t["claimsEnabled"] is True and
            all(type(t[k]) is str and re.fullmatch("[0-9a-f]{64}", t[k]) for k in BINARIES) and
            type(t["timeoutNs"]) is int and t["timeoutNs"] > 0 and
            type(t["budgetUsd"]) in (float, int) and 0 < t["budgetUsd"] < math.inf,
            "Expected a build ID, positive review limits and exported claims")
    return {k: t[k] for k in SETTINGS + BUILD_SETTINGS}


def trials(directory, cases):
    require({p.name for p in directory.iterdir()} == {k + ".json" for k in cases},
            "Expected exactly one live result for every case")
    profile = None
    results = {}
    for key, task in cases.items():
        t = json.loads((directory / (key + ".json")).read_bytes())
        current = identity(t)
        require(profile in (None, current), "Mixed configurations")
        profile = current
        require((t["base"], t["head"]) == (task["base"], task["head"]), "Mismatched commits")
        require(t["status"] in ("complete", "partial", "failed"), "Expected live results")
        require(all(type(t[k]) is int and t[k] >= 0
                    for k in ("confirmed", "unconfirmed", "withheld", "inputTokens",
                              "outputTokens", "providerTurns", "cutoffs", "durationMs")),
                "Invalid trial counters")
        if "reasoningTokens" in t:
            require(type(t["reasoningTokens"]) is int and 0 <= t["reasoningTokens"] <= t["outputTokens"],
                    "Invalid reasoning token count")
        if "costUsd" in t:
            require(type(t["costUsd"]) in (float, int) and 0 <= t["costUsd"] < math.inf,
                    "Invalid trial cost")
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


def blind(runs, refs, *, split="dev"):
    rows = {}
    for trials_by_case in runs.values():
        for key, trial in trials_by_case.items():
            for claim in trial.get("claims", []):
                name, item = candidate(key, claim)
                # Only ReviewBench requires the same file. A later fix
                # can touch a different file from the originating PR.
                if split == "validation":
                    # Hide who reported the bug, its severity and whether a
                    # subsequent commit fixed it until grading is complete.
                    options = {n: {k: ref[k] for k in ("defect", "locations")}
                               for n, ref in refs[key].items()}
                elif split in EXTERNAL:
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


def targets(refs, split):
    if split in EXTERNAL:
        return set(refs)
    return {n for n, r in refs.items() if r["tp_fp"] == "tp"}


CONTEXT_GROUPS = {"diff-only": "DiffOnly", "diff-plus-related-files": "RelatedFiles",
                  "broader-project-context": "ProjectContext"}


def context_scores(counts, refs, eligible, covered):
    # Use the reference labels only after grading. Every accepted target
    # belongs to exactly one group. Multiple reports of one bug count once.
    require(all(refs[key].get("context_required") in CONTEXT_GROUPS for key in eligible),
            "Unknown context label")
    for label, group in CONTEXT_GROUPS.items():
        targets_in_group = {n for n in eligible if refs[n]["context_required"] == label}
        counts["target" + group] += len(targets_in_group)
        counts["found" + group] += len(covered & targets_in_group)
    beyond = {n for n in eligible if refs[n]["context_required"] != "diff-only"}
    counts["beyondDiff"] += len(beyond)
    counts["foundBeyondDiff"] += len(covered & beyond)
    counts["prsWithTargets"] += int(bool(eligible))
    counts["prsWithMatches"] += int(bool(covered))
    counts["prsWithContextMatches"] += int(bool(covered & beyond))


def summarize(results, refs, matches, confirmed_only, *, split="dev"):
    counts = collections.Counter(complete=0, partial=0, failed=0, supported=0,
                                 matchesRejected=0, unmatched=0)
    durations = []
    control_hits = set()
    for key, trial in results.items():
        counts[trial["status"]] += 1
        for metric in ("paths", "verified"):
            counts[metric] += trial.get("coverage", {}).get(metric, 0)
        durations.append(trial["durationMs"])
        for metric in ("inputTokens", "outputTokens", "providerTurns", "cutoffs"):
            counts[metric] += trial[metric]
        # Older runs do not record the last active stage. Only aggregate
        # known codes. Never echo free text or provider messages.
        if trial.get("stoppedAt") in ("diff", "workspace", "map", "worker", "search",
                                      "review", "synthesis", "retry"):
            counts["stoppedAt" + trial["stoppedAt"].capitalize()] += 1
        sources = trial.get("sources", {})
        for metric in ("lookups", "includedLookups", "repeatedLookups", "unavailableLookups",
                       "matched", "limitedLookups", "skippedLookups"):
            counts[metric] += sources.get(metric, 0)
        # Only v2 measures these. Absence of instrumentation in older
        # binaries must not be presented as a failure to cite evidence.
        if trial.get("protocol") == "argus-replay/v2":
            for metric in ("readerLookups", "readerMatches"):
                counts[metric] += sources.get(metric, 0)
            cited = sources.get("citations", {})
            counts["prsWithCitations"] += int(cited.get("edits", 0) > 0)
            counts["editsCitingContext"] += cited.get("edits", 0)
            for kind in ("source", "tests", "docs"):
                counts[kind + "Supplied"] += sources.get("files", {}).get(kind, 0)
                counts[kind + "Cited"] += cited.get(kind, 0)
        eligible = targets(refs[key], split)
        if split == "swe":
            counts["humanComments"] += len(eligible)
        elif split == "repairs":
            counts["snapshots"] += 1
        elif split in ("verified", "validation"):
            counts["knownDefects"] += len(eligible)
        else:
            counts["target"] += len(eligible)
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
        if split == "repairs":
            if covered:
                control_hits.add(key)
        elif split in ("verified", "validation"):
            counts["detectedDefects"] += len(covered)
            if split == "validation":
                fixed = {n for n in eligible if refs[key][n]["laterFix"]}
                counts["laterFixed"] += len(fixed)
                counts["detectedLaterFixed"] += len(covered & fixed)
        elif split == "swe":
            counts["matchedComments"] += len(covered)
            counts["prsWithMatches"] += int(bool(covered))
        else:
            counts["found"] += len(covered)
            context_scores(counts, refs[key], eligible, covered)
    if split in EXTERNAL:
        del counts["matchesRejected"]
        metric = "reportsMatchingHumans" if split == "swe" else "reportsMatchingDefect"
        if split == "repairs":
            counts.update(REPAIRS["outcomes"](REPAIRS["PINS"], results, control_hits, confirmed_only))
            metric = "reportsAllegingTarget"
        counts[metric] = counts.pop("supported")
    counts["medianMs"] = statistics.median(durations)
    counts["p90Ms"] = sorted(durations)[math.ceil(.9 * len(durations)) - 1]
    if all("reasoningTokens" in r for r in results.values()):
        counts["reportedReasoningTokens"] = sum(r["reasoningTokens"] for r in results.values())
    if all("costUsd" in r for r in results.values()):
        counts["reportedCostUsd"] = math.fsum(r["costUsd"] for r in results.values())
    return counts


def matched_targets(key, trial, refs, matches, confirmed_only, split):
    hits = set()
    for claim in trial.get("claims", []):
        if not confirmed_only or claim["confirmed"]:
            hits.update(matches[candidate(key, claim)[0]])
    return hits & targets(refs[key], split)


def contrast(cases, runs, refs, matches, *, split="dev"):
    """Compare matched IDs within each PR, including partial and failed runs."""
    require(split != "repairs", "Use score for paired fixes")
    names = list(runs)
    require(len(names) >= 2 and cases and cases.keys() == refs.keys()
            and all(r.keys() == cases.keys() for r in runs.values()), "Incomplete pairs")
    baseline = runs[names[0]]
    compared = {}
    for name in names[1:]:
        candidate_run = runs[name]
        deltas = [candidate_run[k]["durationMs"] - baseline[k]["durationMs"] for k in cases]
        changes = {"medianPairedMs": statistics.median(deltas)}
        # Report differences without exposing model names to a judge.
        first, other = next(iter(baseline.values())), next(iter(candidate_run.values()))
        changes["differentSettings"] = [k for k in SETTINGS + BUILD_SETTINGS
                                        if first.get(k) != other.get(k)]
        changes["buildsRecorded"] = all(k in first and k in other for k in BINARIES)
        for mode in ("confirmed", "all"):
            counts = collections.Counter(both=0, gained=0, lost=0, more=0, fewer=0, tied=0)
            projects = collections.Counter()
            for key, task in cases.items():
                before, after = [matched_targets(key, run[key], refs, matches,
                                                 mode == "confirmed", split)
                                 for run in (baseline, candidate_run)]
                counts["both"] += len(before & after)
                counts["lost"] += len(before - after)
                counts["gained"] += len(after - before)
                diff = len(after) - len(before)
                counts["more" if diff > 0 else "fewer" if diff < 0 else "tied"] += 1
                projects[task["nwo"].casefold()] += diff
            net = counts["gained"] - counts["lost"]
            changes[mode] = {**counts, "net": net}
            # Count all PRs in each project together. This is a sensitivity
            # check on a selected sample, never a confidence interval.
            if len(projects) > 1:
                changes[mode]["netWithoutOneProject"] = [
                    net - max(projects.values()), net - min(projects.values())]
        compared[name] = changes
    unit = "human comments" if split == "swe" else "known defects" if split in EXTERNAL else "known issues"
    return {"baseline": names[0], "unit": unit,
            "comparisons": compared}


def repeatability(cases, runs, refs, matches, *, split="dev"):
    """Count repeat detections of the same reference, including misses."""
    require(split != "repairs", "Use score for paired fixes")
    require(len(runs) >= 2 and cases and cases.keys() == refs.keys()
            and all(run.keys() == cases.keys() for run in runs.values()), "Incomplete repeats")
    profile = None
    for run in runs.values():
        for key, trial in run.items():
            current = identity(trial)
            require(current["protocol"] == "argus-replay/v2" and profile in (None, current),
                    "Repeat runs must use the same settings and both pinned builds")
            require(all(trial[k] == cases[key][k] for k in ("base", "head")),
                    "Repeat runs must use the same commits")
            profile = current
    result = {"runs": len(runs), "prs": len(cases),
              "alwaysComplete": sum(all(run[k]["status"] == "complete" for run in runs.values())
                                    for k in cases)}
    for mode in ("confirmed", "all"):
        histogram = [0] * (len(runs) + 1)
        per_run = dict.fromkeys(runs, 0)
        for key in cases:
            frequency = collections.Counter()
            for name, run in runs.items():
                hits = matched_targets(key, run[key], refs, matches, mode == "confirmed", split)
                frequency.update(hits)
                per_run[name] += len(hits)
            for target in targets(refs[key], split):
                histogram[frequency[target]] += 1
        result[mode] = dict(foundPerRun=per_run, targetsByRunCount=histogram,
                            never=histogram[0], sometimes=sum(histogram[1:-1]), always=histogram[-1])
    return result


def label(value):
    require(re.fullmatch(r"[a-z0-9][a-z0-9_-]{0,39}", value), "Invalid run name")
    return value


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("work", type=Path, help="private workspace outside the source tree")
    parser.add_argument("--split", choices=(*SUITE, *EXTERNAL), default="dev")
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
    review.add_argument("--resume", action="store_true", help="continue a live run from its missing results")
    for action in ("blind", "score", "compare", "repeatability"):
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
    read = EXTERNAL[args.split]["references"] if args.split in EXTERNAL else references
    refs = read(args.work, cases)
    runs = {n: trials(args.work / "results" / args.split / n, cases) for n in args.names}
    rows = blind(runs, refs, split=args.split)
    if args.action == "blind":
        save(args.sheet, rows)
    else:
        matches = decisions(rows, json.loads(args.sheet.read_bytes()))
        if args.action in ("compare", "repeatability"):
            measure = repeatability if args.action == "repeatability" else contrast
            print(json.dumps(measure(cases, runs, refs, matches, split=args.split),
                             indent=2, sort_keys=True))
            return
        print(json.dumps({name: {scope: summarize(results, refs, matches, scope == "confirmed", split=args.split)
                                 for scope in ("confirmed", "all")}
                          for name, results in runs.items()}, indent=2, sort_keys=True))


if __name__ == "__main__":
    try:
        main()
    except (ValueError, OSError, KeyError, TypeError, subprocess.SubprocessError):
        sys.exit("Study stopped. Check the selected snapshots, settings, result set and judgments.")
