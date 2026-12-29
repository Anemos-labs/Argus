WIDTH = 4


def adjust(level, step):
    """Two plain ints in [-8, 7] produce a sum clipped to [-8, 7]."""
    maximum = (1 << (WIDTH - 1)) - 1
    minimum = -maximum - 1
    return max(minimum, min(maximum, level + step))
