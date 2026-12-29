from periods import remaining


def available(requested, offset, calendar):
    weekday, clock = divmod(requested + offset, 48)
    delay = remaining(weekday, clock, calendar)
    return requested + delay
