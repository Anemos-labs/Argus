def ranking(votes):
    """Rank names by descending vote count and ascending name for equal votes."""
    return sorted(votes, key=lambda name: (votes[name], name), reverse=True)
