"""Group delivered digests by their actual local calendar date."""


def distribution(slots, offset):
    counts = [0] * 7
    for slot in slots:
        counts[((slot + offset) // 48) % 7] += 1
    return counts
