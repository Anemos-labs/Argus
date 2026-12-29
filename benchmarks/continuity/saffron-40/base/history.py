from dataclasses import dataclass

from reader import present


@dataclass(frozen=True)
class Bundle:
    items: dict
    selected: int


def load(code, cutoff, revisions, select):
    available = {
        row["number"]: row
        for row in revisions
        if row["code"] == code
        and row["state"] == "sealed"
        and row["number"] <= cutoff
    }
    if not available:
        return None
    return present(code, Bundle(available, select(available)))
