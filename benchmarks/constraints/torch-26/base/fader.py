def adjust(level, step):
    """Two plain ints in [-8, 7] produce a sum clipped to [-8, 7]."""
    total = level + step
    if total < -8:
        return -8
    if total > 7:
        return 7
    return total
