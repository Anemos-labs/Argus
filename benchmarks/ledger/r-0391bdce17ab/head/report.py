"""Weekly digest planner for a single repository."""

from delivery import available


def run(query):
    return available(query["slot"], query["offset"], query["calendar"])
