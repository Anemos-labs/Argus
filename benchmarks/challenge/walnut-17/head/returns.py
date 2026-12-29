from records import parse
from series import renewals


def eligible(record, planning_day):
    start, months, floor = parse(record)
    if planning_day < floor:
        return False
    milestones = renewals(start, months)
    return milestones[-1] <= planning_day
