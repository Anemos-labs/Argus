import json
from itertools import permutations, product

from ranking import ranking

total = failed = 0
for names in permutations(["Gold", "Ruby", "Aqua"]):
    for counts in product(range(4), repeat=3):
        votes = dict(zip(names, counts))
        expected = [name for score in range(3, -1, -1)
                    for name in ("Aqua", "Gold", "Ruby") if votes[name] == score]
        total += 1
        failed += ranking(votes) != expected
print(json.dumps({"tie-order": [total, failed]}))
