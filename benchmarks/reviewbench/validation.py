"""Validation Bench v0.1. Keep the labels outside every reviewed mirror."""
import hashlib
import json
from pathlib import Path
import tempfile
import urllib.request

REVISION = "96e5d54709397244b9b21899fdb4e7fa8e823dd3"
DATA = ("https://raw.githubusercontent.com/greptileai/validation-bench/"
        + REVISION + "/data/validation-bench-v0.1.jsonl")
DIGEST = "14d43e5893a71a257e3fe15dd87b26ab7f35019069c5000156cca22d74ba5953"
PINS = json.loads(Path(__file__).with_name("validation_cases.json").read_bytes())


def checked(data, cases):
    if hashlib.sha256(data).hexdigest() != DIGEST:
        raise ValueError("Unexpected Validation Bench data")
    result = {}
    for line in data.splitlines():
        row = json.loads(line)
        key = row["repo"].replace("/", "_") + "_" + str(row["pr"])
        if key not in cases:
            continue
        task = cases[key]
        if (key in result or not row["bugs"] or task["nwo"] != row["repo"] or
                task["number"] != row["pr"] or task["files"] != row["changed_files"] or
                task["base"] != row["merge_base_sha"] or task["head"] != row["head_sha"]):
            raise ValueError("Wrong Validation Bench instance")
        result[key] = {str(i): {"defect": bug["description"], "locations": bug["locations"],
                                "laterFix": bug["source"] == "later-fix"}
                       for i, bug in enumerate(row["bugs"])}
    if result.keys() != cases.keys():
        raise ValueError("Missing Validation Bench instance")
    return result


def references(work, cases, download=False):
    path = work / "validation-bench-v0.1.jsonl"
    if not download or path.exists():
        return checked(path.read_bytes(), cases)
    work.mkdir(mode=0o700, parents=True, exist_ok=True)
    with urllib.request.urlopen(DATA, timeout=60) as response:
        data = response.read(3 << 20)
    refs = checked(data, cases)
    # A failed download must not leave something that looks ready for use.
    with tempfile.TemporaryDirectory(dir=work) as temp:
        staged = Path(temp) / path.name
        staged.write_bytes(data)
        staged.replace(path)
    return refs
