def remaining(weekday, clock, calendar):
    start = calendar["start"]
    elapsed = (clock - start) % 48
    if elapsed >= calendar["duration"]:
        return 0

    label = weekday - int(clock < start)
    if label % 7 not in calendar["days"]:
        return 0
    return calendar["duration"] - elapsed
