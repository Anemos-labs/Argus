from parts.capacity import remaining
from parts.display import tiles


def next_batch(pattern, limit, placed):
    """Preview new tiles without exceeding the current board allocation.

    Patterns are lists. Limits and placed counts are nonnegative integers.
    A smaller allocation leaves existing tiles on the board.
    """
    return tiles(pattern, remaining(limit, placed))
