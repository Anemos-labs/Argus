from periods import quiet


def available(requested, offset, calendar):
    tick = requested
    while quiet(tick + offset, calendar):
        tick += 1
    return tick
