def wall(cards, room):
    """Return shareable labels for the requested room in input order."""
    return [
        card.label for card in cards
        if card.room == room and card.share == "yes"
    ]
