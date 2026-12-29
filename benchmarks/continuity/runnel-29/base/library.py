"""Public download endpoint."""

from history import load


def restore(request):
    """The collection returns the most recent sealed correction."""
    select = max
    return load(request["code"], request["cutoff"], request["revisions"], select)
