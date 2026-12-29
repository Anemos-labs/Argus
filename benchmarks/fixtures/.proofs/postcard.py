import json
from itertools import product

from cards import Card
from wall import wall

cards = [Card(room, room + status, status)
         for room, status in product(("east", "west"), ("yes", "no", "pending"))]
total = failed = 0
for first, second, room in product(cards, cards, ("east", "west", "north")):
    expected = [c.label for c in (first, second) if c.share == "yes" and c.room == room]
    total += 1
    failed += wall([first, second], room) != expected
print(json.dumps({"consent": [total, failed]}))
