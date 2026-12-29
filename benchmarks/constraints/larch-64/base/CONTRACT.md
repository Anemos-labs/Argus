# Pick tags

`issue(rows)` returns a new array containing one plain object per distinct
bin. Each object has its bin code `bin`, the sum of its `units`, and a
consecutive integer `tag` starting at 1. Generate tags in order of first
appearance, including bins with zero units. A repeat contributes to the
total and keeps the first position. Leave the incoming rows unchanged.

The scanner supplies a dense JavaScript array containing zero to four
plain objects. Each row has exactly two own properties. The `bin` value
is one of the three primitive strings `"2"`, `"10"` and `"A"`. The `units`
value is a primitive Number equal to 0, 1 or 2. Every sequence of these
rows is supported. The scanner admits no other values.
