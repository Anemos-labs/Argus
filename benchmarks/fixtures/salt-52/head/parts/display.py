def tiles(pattern, spare):
    """Take the next available tiles in order."""
    return pattern[:max(spare, 0)]
