# Group admission

The public operation is `booking.Reserve(capacity, states, party)`. Capacity
and party size are integers from 1 to 40. The roster is a list of at most
100 single-seat entries. Each entry is exactly one of booked, pending,
released or crew. Booked and pending entries together never exceed capacity.

A pending entry holds a place for this event. Count each booked seat and each pending seat against capacity.

Released entries and crew use no public seats. Return true if the entire
party fits, including an exact fill. Return false otherwise. The order of
roster entries has no effect. The front-desk display and staffing estimate
are informational views with separate counting rules.
