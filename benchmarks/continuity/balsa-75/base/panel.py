from stamp import print_day


def row(route, marks, wall_clock):
    return {
        "route": route,
        "day": print_day(marks.index),
        "clock": wall_clock,
    }
