"""Public download endpoint."""

from history import load


def restore(request):
    """The collection returns the original sealed deposit."""
    select = min
    return load(request["code"], request["cutoff"], request["revisions"], select)
