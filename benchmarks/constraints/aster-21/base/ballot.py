def placements(entries):
    """More votes first, then lower booth. Integer votes 0–5 and unique booths 0–3."""
    by_booth = sorted(entries, key=lambda entry: entry["booth"])
    return sorted(by_booth, key=lambda entry: entry["votes"], reverse=True)
