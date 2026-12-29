# Code map search

Search receives a resolved in-memory baseline. Its paths are unique,
sorted, and case sensitive. A literal path match comes first. Every
other path containing the query, ignoring case, follows in path order.
Select the first result as focus and show its incoming and outgoing links.

Count every match even if the display list is full. Truncation signals
limits on matches or links and partial source data. Queries arrive
validated and nonempty.
