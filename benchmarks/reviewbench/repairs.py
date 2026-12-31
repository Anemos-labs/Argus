"""Paired controls derived from CR-Bench Verified, separate from defect recall."""

import collections
from pathlib import Path
import runpy


VERIFIED = runpy.run_path(str(Path(__file__).with_name("verified.py")))
# All selected rows where git apply --cached accepts the complete pinned
# later fix on the proposed revision. No manual patch edits or three-way merge.
FIXED = {
    12: "ae80a68abde6e680f55e27ea455dd3c26ccbfb19",
    65: "435498d37b67151b5f52ca4ea292aee1c4bdfc05",
    90: "6597a3afe38bd9b5c3f3b9c745ffdb70fcf6dd73",
    94: "604e0945473db32f6971c5fd63bfa36322023ac9",
    107: "0ef01a9422999ca795b40625fb37685ce12d96fb",
    114: "be6f7bf35a89627181f28737ccaea30096110db9",
    117: "d35e2f8c626c480f201f6cbf649207e162006306",
}
ORIGINAL = {k: v for k, v in VERIFIED["PINS"].items() if v["row"] in FIXED}


def pairs(original):
    cases = {}
    for i, (name, task) in enumerate(original.items()):
        heads = (task["head"], FIXED[task["row"]])
        for head in reversed(heads) if i % 2 else heads:
            # Pseudonyms keep pair membership and the arm off the sheet.
            key = "snapshot_" + head[:12]
            if key in cases:
                raise ValueError("Duplicate control")
            cases[key] = dict(nwo=task["nwo"], base=task["base"], head=head, origin=name)
    if len(cases) != 2 * len(FIXED):
        raise ValueError("Missing control")
    return cases


PINS = pairs(ORIGINAL)


def references(work, cases, download=False):
    refs = VERIFIED["references"](work, ORIGINAL, download)
    return {k: refs[t["origin"]] for k, t in cases.items()}


def apply_fix(git, repo, original, patch):
    """Build a deterministic, parentless snapshot. Only in a fresh mirror."""
    if git(repo, "rev-parse", "HEAD").strip().decode() != original:
        raise ValueError("Mismatched PR")
    git(repo, "read-tree", original)
    git(repo, "apply", "--cached", "--whitespace=nowarn", "-", payload=patch.encode())
    tree = git(repo, "write-tree")
    if tree == git(repo, "rev-parse", original + "^{tree}"):
        raise ValueError("Unchanged tree")
    who = b"Argus <benchmark@example.invalid> 1700000000 +0000\n"
    commit = b"tree " + tree + b"author " + who + b"committer " + who + b"\nSnapshot\n"
    return git(repo, "hash-object", "-t", "commit", "-w", "--stdin",
               payload=commit).strip().decode()


def prepare(repo, task, ref, git, mirror, verify):
    original = ORIGINAL[task["origin"]]

    def finish(stage):
        verify(stage, original)
        if task["head"] == original["head"]:
            return
        actual = apply_fix(git, stage, original["head"], ref["0"]["laterFix"])
        if actual != task["head"]:
            raise ValueError("Unexpected patched snapshot")
        git(stage, "read-tree", "--empty")
        git(stage, "update-ref", "--no-deref", "HEAD", actual, original["head"])

    mirror(repo, original["nwo"], original["base"], original["head"], finish=finish)


def outcomes(cases, results, hits, confirmed_only):
    # A withheld report can be the missing hit. Never credit disappearance
    # unless the review of both trees finished and all relevant claims are visible.
    tally = collections.Counter(pairs=len(cases) // 2, incompletePairs=0,
                                beforeOnly=0, both=0, afterOnly=0, neither=0)
    groups = collections.defaultdict(dict)
    for k, t in cases.items():
        if results[k]["head"] != t["head"] or results[k]["base"] != t["base"]:
            raise ValueError("Unexpected control result")
        after = t["head"] != ORIGINAL[t["origin"]]["head"]
        groups[t["origin"]][after] = k
    for group in groups.values():
        before, after = group[False], group[True]
        for k in (before, after):
            row = results[k]
            hidden = (row["confirmed"] > sum(c["confirmed"] for c in row.get("claims", []))
                      if confirmed_only else row["withheld"] > 0)
            if row["status"] != "complete" or hidden:
                tally["incompletePairs"] += 1
                break
        else:
            if before in hits:
                tally["both" if after in hits else "beforeOnly"] += 1
            else:
                tally["afterOnly" if after in hits else "neither"] += 1
    return tally
