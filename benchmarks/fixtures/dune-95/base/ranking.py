def ranking(votes):
    """Rank names by descending vote count and ascending name for equal votes."""
    names = sorted(votes)
    names.sort(key=votes.get, reverse=True)
    return names
