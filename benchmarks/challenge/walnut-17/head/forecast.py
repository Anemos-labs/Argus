from records import parse, stock
from series import renewals


def header(rows):
    return f"In studio {len(stock(rows))}"


def milestones(row):
    closed, count, _ = parse(row)
    return [day.isoformat() for day in renewals(closed, count)]
