from ballot import placements


def line_up(entries):
    """Return booth numbers in board order."""
    return [entry["booth"] for entry in placements(entries)]
