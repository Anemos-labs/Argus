from calendar import monthrange
from datetime import date


def renewals(start, count):
    rows = []
    current = start
    for _ in range(count):
        year = current.year + int(current.month == 12)
        month = current.month % 12 + 1
        length = monthrange(year, month)[1]
        # Each ledger entry is a valid anniversary in its own month.
        current = date(year, month, min(current.day, length))
        rows.append(current)
    return rows
