from datetime import date

from returns import eligible


def select(request):
    planning_day = date.fromisoformat(request["as_of"])
    return [record["id"] for record in request["folders"]
            if eligible(record, planning_day)]
