import json
from itertools import product

from mosaic import next_batch

total = failed = 0
for size, limit, placed in product(range(6), repeat=3):
    pattern = list(range(size))
    expected = [tile for index, tile in enumerate(pattern) if placed + index < limit]
    total += 1
    failed += next_batch(pattern, limit, placed) != expected
print(json.dumps({"allocation": [total, failed]}))
