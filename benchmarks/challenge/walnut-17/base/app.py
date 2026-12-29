from datetime import date

from records import parse
from returns import anniversary


def select(request):
    as_of = date.fromisoformat(request["as_of"])
    result = []
    for row in request["folders"]:
        start, months, floor = parse(row)
        if as_of >= max(floor, anniversary(start, months)):
            result.append(row["id"])
    return result
