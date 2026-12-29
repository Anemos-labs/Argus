from itertools import chain
from typing import NamedTuple


class Event(NamedTuple):
    """Versions increase per artist and are unique for that artist."""

    artist: str
    version: int
    show: bool


def combine(batches):
    """Each collection point sends its own batch in arrival order."""
    return chain.from_iterable(batches)
