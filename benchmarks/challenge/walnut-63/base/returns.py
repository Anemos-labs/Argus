from calendar import monthrange
from datetime import date


def anniversary(start, months):
    bump, month = divmod(start.month - 1 + months, 12)
    year = start.year + bump
    length = monthrange(year, month + 1)[1]
    return date(year, month + 1, min(start.day, length))
