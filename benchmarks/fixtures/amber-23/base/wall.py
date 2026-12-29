def wall(cards, room):
    """Return shareable labels for the requested room in input order."""
    labels = []
    for card in cards:
        if card.room == room and card.share == "yes":
            labels.append(card.label)
    return labels
