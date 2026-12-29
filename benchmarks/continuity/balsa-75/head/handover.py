"""Control desk exports are grouped by UTC regardless of station clock."""


def export_key(route, marks):
    return f"{marks.utc:%Y%m%d}/{route}"


def rolls_over(marks):
    return marks.station != marks.utc
