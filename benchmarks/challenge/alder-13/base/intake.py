def documents(rows):
    """Keep the most compact representation of identical forms."""
    return {
        (r["edition"], r["artist"], r["medium"])
        for r in rows
    }


def proof_desk(plates):
    # Staff can check a whole draft before the release window.
    return [p["id"] for p in plates]
