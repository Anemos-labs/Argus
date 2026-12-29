"""Independent contract tables and finite request grids. Never part of a review."""

from functools import lru_cache
from itertools import product


# Each rule returns an exact output. Mask zero implements the public contract.
# Optional mask bits model the alternate behavior of individual edited lines.

def card_request(a, b, c, d, e, f):
    return {"slug": "iris", "organization": {"interval": a, "layout": b},
            "group": {"interval": c, "layout": d}, "repository": {"interval": e, "layout": f}}


def card_grid():
    for values in product((0, 7), ("list", "tiles"), (None, 0, 7), (None, "list", "tiles"),
                          (None, 0, 7), (None, "list", "tiles")):
        yield card_request(*values)


def card_rule(q, mask):
    group = {k: v for k, v in q["group"].items() if v is not None}
    local = {k: v for k, v in q["repository"].items() if v is not None}
    if mask and local:
        group = {}
    return {"slug": q["slug"]} | q["organization"] | group | local


def card_examples():
    yield card_request(7, "list", 3, "tiles", 0, None), {"slug": "iris", "interval": 0, "layout": "tiles"}
    yield card_request(9, "list", 0, None, None, "tiles"), {"slug": "iris", "interval": 0, "layout": "tiles"}
    yield card_request(1, "tiles", None, None, None, None), {"slug": "iris", "interval": 1, "layout": "tiles"}
    yield card_request(4, "tiles", 2, "tiles", 30, "list"), {"slug": "iris", "interval": 30, "layout": "list"}


def journal(actions, reverse=False):
    events = [dict(by=who, origin=kind, edition=version, vote=vote, stamp=i)
              for i, (who, kind, version, vote) in enumerate(actions, 1)]
    return {"assigned": ["nia", "eve"], "edition": 2, "events": events[::-1] if reverse else events}


def journal_grid():
    alphabet = tuple(product(("nia", "eve"), ("person", "automatic"), (1, 2), ("accept", "withdraw")))
    for n in range(4):
        for actions in product(alphabet, repeat=n):
            yield journal(actions)
            if n > 1:
                yield journal(actions, reverse=True)


def journal_rule(q, mask):
    names = []
    for name in q["assigned"]:
        applicable = [row for row in q["events"]
                      if row["by"] == name and row["edition"] == q["edition"]
                      and (mask & 1 or row["origin"] == "person")
                      and (not mask & 2 or row["vote"] != "withdraw")]
        if applicable and max(applicable, key=lambda row: row["stamp"])["vote"] == "accept":
            names.append(name)
    return names


def journal_examples():
    agreed = ("nia", "person", 2, "accept")
    cancelled = ("nia", "person", 2, "withdraw")
    automatic = ("eve", "automatic", 2, "accept")
    yield journal([agreed, cancelled]), []
    yield journal([automatic]), []
    yield journal([agreed, cancelled, automatic], True), []
    yield journal([("eve", "person", 2, "accept"), agreed, ("nia", "person", 1, "withdraw"),
                   ("other", "person", 2, "accept")]), ["nia", "eve"]
    yield journal([agreed, ("nia", "automatic", 2, "withdraw")]), ["nia"]


def reminder(codes, future=True, reverse=False):
    identities = [
        ("luna", "docs", 1), ("orion", "docs", 1), ("luna", "ops", 1),
        ("luna", "docs", 2), ("orion", "ops", 1),
    ]
    keys = [dict(installation=desk, slug=slug, number=n) for desk, slug, n in identities]
    queue = [keys[i] | dict(code=code, opened=2, due=3 if i < 3 else 4 + int(future))
             for i, code in enumerate(("L1", "O1", "L2", "L3"))]
    history = [(0, 1), (0, 2), (0, 4), (1, 1), (1, 3), (2, 1), (2, 2), (3, 4), (4, 3)]
    receipts = [keys[history[j][0]] | {"day": history[j][1]} for j in codes]
    return {"today": 4, "queue": queue[::-1] if reverse else queue,
            "receipts": receipts[::-1] if reverse else receipts}


def reminder_grid():
    for bits, future, reverse in product(range(512), (False, True), (False, True)):
        yield reminder([i for i in range(9) if bits & (1 << i)], future, reverse)


def reminder_rule(q, mask):
    result = []
    for job in q["queue"]:
        matching = [receipt["day"] for receipt in q["receipts"]
                    if receipt["slug"] == job["slug"] and receipt["number"] == job["number"]
                    and (mask & 1 or receipt["installation"] == job["installation"])]
        valid = [day >= job["opened"] for day in matching]
        seen = bool(matching) and (all(valid) if mask & 2 else any(valid))
        if job["due"] <= q["today"] and not seen:
            result.append(job["code"])
    return result


def reminder_examples():
    yield reminder([]), ["L1", "O1", "L2"]
    yield reminder([1], False), ["O1", "L2", "L3"]
    yield reminder([0, 2, 8]), ["O1", "L2"]
    yield reminder([3, 4, 5, 6, 7], False), ["L1"]
    yield reminder([0, 2, 3, 4, 6, 7], False, True), []


def rollback(n, target, current, recorded, before, saved):
    snapshots = [dict(Number=number, Organization=recorded, Override=saved if target == i else 8)
                 for i, number in enumerate([3, 7, 12][:n])]
    return dict(Organization=current, Current=before, Target=snapshots[target]["Number"],
                Next=21, Snapshots=snapshots)


def rollback_grid():
    for n in range(1, 4):
        for data in product(range(n), (0, 4), (0, 4), (None, 0, 5), (None, 0, 5)):
            yield rollback(n, *data)


def rollback_rule(q, mask):
    archive = {s["Number"]: s for s in q["Snapshots"]}
    revision = archive[q["Target"]]
    value = revision["Override"]
    if mask & 1 and value is None:
        value = revision["Organization"]
    keys = {n for n in archive if not mask & 2 or n <= q["Target"]}
    return dict(Override=value, Effective=q["Organization"] if value is None else value,
                Undo=q["Current"], History=sorted(keys | {q["Next"]}))


def rollback_examples():
    yield rollback(3, 1, 7, 2, 0, None), dict(Override=None, Effective=7, Undo=0, History=[3, 7, 12, 21])
    yield rollback(2, 0, 4, 8, None, 0), dict(Override=0, Effective=0, Undo=None, History=[3, 7, 21])
    yield rollback(1, 0, 9, 9, 2, None), dict(Override=None, Effective=9, Undo=2, History=[3, 21])
    yield rollback(3, 2, 0, 9, None, 6), dict(Override=6, Effective=6, Undo=None, History=[3, 7, 12, 21])


def history(tags, limit, reverse=False):
    records = [("north", 17), ("south", 2), ("north", 5), ("north", 12), ("south", 19)]
    rows = [dict(Project=p, Number=n, State="running" if tag == "r" else "complete", Bookmark=tag == "s")
            for tag, (p, n) in zip(tags, records, strict=True) if tag != "-"]
    return {"Runs": rows[::-1] if reverse else rows, "Limit": limit}


def history_grid():
    for tags in product("-ros", repeat=5):
        for limit in range(3):
            yield history(tags, limit)
            if tags.count("-") < 4:
                yield history(tags, limit, reverse=True)


def history_rule(q, mask):
    visible = set()
    for row in q["Runs"]:
        competing = [other["Number"] for other in q["Runs"]
                     if other["Project"] == row["Project"] and other["State"] == "complete"
                     and (mask or not other["Bookmark"])]
        ahead = sum(n > row["Number"] for n in competing)
        if row["State"] == "running" or row["Bookmark"] or ahead < q["Limit"]:
            visible.add(row["Number"])
    return sorted(visible)


def history_examples():
    yield history("s-oo-", 1), [12, 17]
    yield history("rrros", 0), [2, 5, 17, 19]
    yield history("oooos", 1, True), [2, 17, 19]
    yield history("-----", 2), []


def meters(codes, repos=("oak",)):
    events = [
        ("oak", "main", 1, "opened", 3), ("oak", "main", 1, "finished", 2),
        ("oak", "main", 2, "opened", 1), ("oak", "backup", 1, "opened", 4),
        ("fern", "main", 1, "opened", 6), ("fern", "main", 1, "finished", 1),
        ("reed", "main", 1, "opened", 5),
    ]
    rows = [dict(zip(("slug", "feed", "packet", "counter", "amount"), events[i], strict=True))
            for i in codes]
    return {"repositories": list(repos), "deliveries": rows}


def meter_grid():
    for n in range(4):
        for codes in product(range(7), repeat=n):
            yield meters(codes)
            yield meters(codes, ("fern", "oak", "ash"))


def meter_rule(q, mask):
    response = []
    for slug in q["repositories"]:
        rows = [item for item in q["deliveries"] if item["slug"] == slug]
        if mask:
            rows = [row for pos, row in enumerate(rows) if not any(
                other["feed"] == row["feed"] and other["packet"] == row["packet"]
                for other in rows[pos+1:])]
        totals = {"slug": slug, "opened": 0, "finished": 0}
        observations = {(x["feed"], x["packet"], x["counter"], x["amount"]) for x in rows}
        for _, _, metric, value in observations:
            totals[metric] += value
        response.append(totals)
    return response


def meter_examples():
    yield meters([0, 0, 1]), [dict(slug="oak", opened=3, finished=2)]
    yield meters([4, 5, 4, 0, 3], ("fern", "oak")), [
        dict(slug="fern", opened=6, finished=1), dict(slug="oak", opened=7, finished=0)]
    yield meters([6, 2, 2]), [dict(slug="oak", opened=1, finished=0)]
    yield meters([0], ()), []


def digest_slot(slot, offset, days, start, duration):
    return {"slot": slot, "offset": offset, "calendar": {
        "days": list(days), "start": start, "duration": duration}}


def clock_grid():
    patterns = [(), (0,), (6,), (0, 1, 4, 6), tuple(range(7))]
    for slot, offset, days, shape in product(range(336), (-7, 0, 11), patterns, ((46, 4), (16, 8), (40, 8))):
        yield digest_slot(slot, offset, days, *shape)


@lru_cache(maxsize=128)
def week(days, start, duration, mask):
    # Paint every quiet cell of a 336-slot week. Each window is shorter
    # than a day, so its end is the first available slot from every cell.
    painted = {}
    for weekday in days:
        for distance in range(duration):
            tick = start + distance
            if mask:
                tick %= 48
            painted[(weekday * 48 + tick) % 336] = duration - distance
    return painted


def clock_rule(q, mask):
    cal = q["calendar"]
    blocked = week(tuple(cal["days"]), cal["start"], cal["duration"], mask)
    position = (q["slot"] + q["offset"]) % 336
    return q["slot"] + blocked.get(position, 0)


def clock_examples():
    yield digest_slot(48, 0, [0], 46, 4), 50
    yield digest_slot(0, 0, [6], 46, 4), 2
    yield digest_slot(0, 0, [0], 46, 4), 0
    yield digest_slot(45, 2, [0], 46, 4), 48
    yield digest_slot(335, 0, [6], 46, 4), 338
    yield digest_slot(100, 0, [2], 4, 8), 108
    yield digest_slot(0, -1, [6], 46, 4), 3


def board(*projects):
    return {"projects": [dict(slug=chr(97+i), paused=p, total=n, finished=x)
                         for i, (p, n, x) in enumerate(projects)]}


def board_grid():
    options = [(paused, total, done) for paused in (False, True)
               for total in range(7) for done in range(total + 1)]
    for first, second in product(options, repeat=2):
        yield board(first, second)


def round_half_up(points, volume):
    whole, remainder = divmod(points, volume)
    return whole + int(2 * remainder >= volume)


def board_rule(q, mask):
    included = [row for row in q["projects"] if row["total"] and not row["paused"]]
    displayed = [round_half_up(100 * row["finished"], row["total"]) for row in included]
    volume = sum(row["total"] for row in included)
    points = sum(p * row["total"] if mask else 100 * row["finished"] for p, row in zip(displayed, included))
    cards = [dict(slug=r["slug"], percent=p) for r, p in zip(included, displayed)]
    return {"cards": cards, "percent": round_half_up(points, volume) if volume else None}


def board_examples():
    yield board((False, 3, 1), (False, 4, 1)), dict(
        cards=[dict(slug="a", percent=33), dict(slug="b", percent=25)], percent=29)
    yield board((True, 4, 1), (False, 8, 1)), dict(cards=[dict(slug="b", percent=13)], percent=13)
    yield board((False, 3, 2), (False, 6, 5)), dict(
        cards=[dict(slug="a", percent=67), dict(slug="b", percent=83)], percent=78)
    yield board((False, 0, 0), (True, 100, 100)), dict(cards=[], percent=None)
    yield board(), dict(cards=[], percent=None)


CONTRACTS = {
    "sheets": (card_examples, card_grid, card_rule),
    "register": (journal_examples, journal_grid, journal_rule),
    "notices": (reminder_examples, reminder_grid, reminder_rule),
    "rollback": (rollback_examples, rollback_grid, rollback_rule),
    "window": (history_examples, history_grid, history_rule),
    "counters": (meter_examples, meter_grid, meter_rule),
    "clock": (clock_examples, clock_grid, clock_rule),
    "digest": (board_examples, board_grid, board_rule),
}
