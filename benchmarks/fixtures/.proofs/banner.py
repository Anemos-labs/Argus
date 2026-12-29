import json
from itertools import permutations

from billboard import billboard
from ribbonbox.merge import Event

items = (Event("Jay", 1, True), Event("Jay", 2, False),
         Event("Ari", 1, False), Event("Ari", 3, True))
total = failed = 0
for order in permutations(items):
    for split in range(len(order) + 1):
        total += 1
        failed += billboard([order[:split], order[split:]]) != ["Ari"]
print(json.dumps({"recency": [total, failed]}))
