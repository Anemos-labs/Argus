from typing import Literal, NamedTuple


class Card(NamedTuple):
    """Only an explicit yes lets a label appear on the public wall."""

    room: str
    label: str
    share: Literal["yes", "no", "pending"]
