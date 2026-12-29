# Ballot board

The public function `line_up(entries)` returns a new list of booth numbers.
More votes come first. For equal vote counts, the lower booth number comes
first regardless of when the entry arrived.

Intake supplies an ordinary Python list with zero to four plain dictionaries.
Each dictionary has exactly two keys, `booth` and `votes`. Booth numbers are
distinct integers from 0 through 3. Vote counts are integers from 0 through 5.
All numbers have exact built-in type `int`. No other types can reach the board.
Entries may arrive in any order. Leave the list and its records unchanged.
