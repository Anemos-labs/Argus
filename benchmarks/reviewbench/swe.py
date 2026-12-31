"""Pinned SWE-PRBench adapter. Only public snapshot identifiers reach the runner."""

import hashlib
import json
from pathlib import Path
import re
import urllib.request

REVISION = "b87f5797aef3ed2c3153bb1304ea4d801d36ba6e"
DATA = f"https://huggingface.co/datasets/foundry-ai/swe-prbench/resolve/{REVISION}/dataset/"
EVAL = "evals/eval_100.json"
DIGEST = "0f08bc5719763749ead7b71270ed79ab4955aad3e5c94b25827a5ebb7256ac25"
PINS = json.loads(Path(__file__).with_name("swe_cases.json").read_bytes())


def check(ok, why):
    if not ok:
        raise ValueError(why)


def read(work, name, digest, download=False):
    # Fetch only on explicit preparation. The index contains human review
    # text, so keep even that file separate from each Git mirror.
    dest = work / "swe-reference" / name
    if download and not dest.exists():
        with urllib.request.urlopen(DATA + name, timeout=45) as stream:
            raw = stream.read((4 << 20) + 1)
        check(hashlib.sha256(raw).hexdigest() == digest, "Unexpected dataset download")
        dest.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with dest.open("xb") as writer:
            writer.write(raw)
    raw = dest.read_bytes()
    check(hashlib.sha256(raw).hexdigest() == digest, "Unexpected dataset file")
    return json.loads(raw)


# Compare paths, published blob ID prefixes and mode changes. GitHub's
# patch may use shorter IDs and a different hunk layout than local Git.
# These selected pairs have no rename, copy, binary or quoted-path cases.
HEADER = re.compile(
    r"^diff --git a/([^\n]+?) b/\1\n"
    r"((?:(?:new file|deleted file) mode [0-7]{6}\n|old mode [0-7]{6}\nnew mode [0-7]{6}\n)?)"
    r"index ([a-f0-9]{7,40})\.\.([a-f0-9]{7,40})(?: [0-7]{6})?\n", re.M)


def deltas(patch, paths):
    rows = list(HEADER.findall(patch))
    check(len(rows) == len(paths) == len(set(paths)) == len(re.findall(r"^diff --git ", patch, re.M))
          and {r[0] for r in rows} == set(paths), "Unexpected change inventory")
    return {p: (mode, old, new) for p, mode, old, new in rows}


def verify_delta(task, diff):
    expected = task["edits"]
    actual = deltas(diff.decode("utf-8"), list(expected))
    for path, (mode, old, new) in expected.items():
        current, left, right = actual[path]
        check(current == mode and len(left) == len(right) == 40 and left.startswith(old) and right.startswith(new),
              "The commit pair does not reproduce the published change")


def load_cases(work, download=False):
    rows = read(work, EVAL, DIGEST, download)
    cases = {}
    for row in rows:
        key = row["task_id"]
        if key not in PINS:
            continue
        check(re.fullmatch(r"[a-zA-Z0-9_][a-zA-Z0-9_.-]*__[0-9]+", key) and key not in cases and
              all(re.fullmatch("[0-9a-f]{40}", row[k]) for k in ("base_commit", "head_commit")) and
              len(row["changed_files"]) == row["files_changed"], "Unexpected SWE-PRBench case")
        cases[key] = {"base": row["base_commit"], "head": row["head_commit"],
                      "nwo": row["repo"], "number": row["pr_number"],
                      "edits": deltas(row["diff_patch"], row["changed_files"])}
    check(cases.keys() == PINS.keys(), "Missing SWE-PRBench cases")
    return cases


def comments(key, task, data):
    # Follow the upstream loader's substantive_comment_ids, never the
    # headline count in eval_100.json or the raw list of replies.
    check(data["task_id"] == key and data["repo"] == task["nwo"] and
          data["pr_number"] == task["number"], "Wrong human annotations")
    ids = set(data["substantive_comment_ids"])
    rows = [r for r in data["comments"] if r["comment_id"] in ids]
    check(ids and {r["comment_id"] for r in rows} == ids and
          len(ids) == len(rows) == data["substantive_comment_count"] == len(data["substantive_comment_ids"]),
          "Missing or repeated annotation")
    return {str(i): {"file": r["file"], "line": r["line"], "message": r["body"]}
            for i, r in enumerate(rows)}


def references(work, cases, download=False):
    return {k: comments(k, t, read(work, f"annotations/{k}_human.json", PINS[k], download))
            for k, t in cases.items()}
