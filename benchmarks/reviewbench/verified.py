"""Frozen PRs from CR-Bench Verified. Keep the later fixes off the worker."""

import hashlib
import json
from pathlib import Path
import urllib.request

REVISION = "be762b011956592b5f683c354c2b962c154d7028"
PAGE = ("https://datasets-server.huggingface.co/rows?dataset=rghosh8%2Fcr-bench-verified"
        "&config=default&split=train&offset={}&length=100")
PINS = json.loads(Path(__file__).with_name("verified_cases.json").read_bytes())


def digest(value):
    data = json.dumps(value, sort_keys=True, ensure_ascii=False, separators=(",", ":"))
    return hashlib.sha256(data.encode()).hexdigest()


def verify_delta(task, stats):
    # The selection has no renames. Two binary fixtures in one PR count
    # toward file coverage but do not have text line counts on GitHub.
    paths = []
    added = removed = 0
    for row in stats.removesuffix(b"\0").split(b"\0"):
        left, right, path = row.split(b"\t", 2)
        paths.append(path.decode("utf-8"))
        if (left, right) != (b"-", b"-"):
            added += int(left)
            removed += int(right)
    if (len(paths) != len(set(paths)) or len(paths) != task["files"] or
            added != task["added"] or removed != task["removed"] or
            digest(sorted(paths)) != task["paths"]):
        raise ValueError("Commit pair does not match the PR")


def checked(task, row):
    if (row["repo"] != task["nwo"] or row["bug_origin_pr"] != task["number"] or
            digest(row) != task["reference"] or not row["correct_fix"] or not row["bug_description"]):
        raise ValueError("Unexpected CR-Bench label or instance")
    return {"0": {"defect": row["bug_description"], "laterFix": row["correct_fix"]}}


def download_labels(root, cases):
    # The rows API follows the current dataset. Reject a different
    # revision and verify each selected row before saving it separately.
    for offset in (0, 100):
        tasks = {t["row"]: (k, t) for k, t in cases.items()
                 if offset <= t["row"] < offset + 100 and not (root / (k + ".json")).exists()}
        if not tasks:
            continue
        with urllib.request.urlopen(PAGE.format(offset), timeout=45) as response:
            if response.getheader("X-Revision") != REVISION:
                raise ValueError("Unexpected CR-Bench revision")
            page = json.loads(response.read(8 << 20))
        if page["partial"] or page["num_rows_total"] != 174:
            raise ValueError("Incomplete CR-Bench data")
        for item in page["rows"]:
            if item["row_idx"] not in tasks or item["truncated_cells"]:
                continue
            key, task = tasks.pop(item["row_idx"])
            checked(task, item["row"])
            with (root / (key + ".json")).open("x", encoding="utf-8") as out:
                json.dump(item["row"], out)
        if tasks:
            raise ValueError("Missing CR-Bench instances")


def references(work, cases, download=False):
    root = work / "verified-reference"
    if download:
        root.mkdir(mode=0o700, parents=True, exist_ok=True)
        download_labels(root, cases)
    return {k: checked(t, json.loads((root / (k + ".json")).read_bytes())) for k, t in cases.items()}
