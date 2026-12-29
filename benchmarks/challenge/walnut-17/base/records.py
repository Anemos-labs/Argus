from datetime import date


def parse(row):
    closed = date.fromisoformat(row["closed"])
    earliest = row.get("earliest")
    floor = date.fromisoformat(earliest) if earliest else closed
    return closed, row["term"], floor


def stock(folders):
    """The front desk sees all folders, including those still held."""
    return [row["id"] for row in folders]
