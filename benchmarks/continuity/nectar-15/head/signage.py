"""Platform signs are read by passengers in the station."""


def banner(route, marks, clock):
    return f"{route} {marks.station:%d %b} {clock}"


def departure_batch(marks):
    return marks.index.year, marks.index.month
