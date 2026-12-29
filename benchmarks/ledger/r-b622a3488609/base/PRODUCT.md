# Weekly project digest

The public operation `report.run(query)` returns the first allowed UTC slot
at or after the requested slot. Slots are integer half hours. Slot zero is
Monday at 00:00 UTC. The supplied project offset is a fixed integer number
of slots from -24 through 28. Local slot equals UTC slot plus offset. The
weekly calendar repeats in both directions, including before slot zero.

The project has a list of distinct local weekdays numbered 0 through 6,
Monday first. On every listed weekday, quiet time begins at the same local
slot of day `start` from 0 through 47. It lasts `duration` consecutive
slots from 1 through 47. The first slot is quiet and the ending slot is
available. A window continues across midnight even if the following
weekday is absent. Only the starting weekday controls a window.

The requested slot is nonnegative. Return an absolute integer UTC slot,
even when the result falls in another week. Leave the request unchanged.
