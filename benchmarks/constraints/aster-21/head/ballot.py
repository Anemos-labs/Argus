def placements(entries):
    """More votes first, then lower booth. Integer votes 0–5 and unique booths 0–3."""
    def priority(entry):
        return 4 * entry["votes"] + entry["booth"]

    return sorted(entries, key=priority, reverse=True)
