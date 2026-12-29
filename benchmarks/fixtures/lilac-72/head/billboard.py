from ribbonbox.merge import combine
from ribbonbox.state import decisions


def billboard(batches):
    """Only artists whose most recent decision permits showing may appear."""
    current = decisions(combine(batches))
    return sorted(name for name, show in current.items() if show)
