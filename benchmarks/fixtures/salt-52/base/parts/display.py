def tiles(pattern, spare):
    """Take the next available tiles in order."""
    return [tile for index, tile in enumerate(pattern) if index < spare]
