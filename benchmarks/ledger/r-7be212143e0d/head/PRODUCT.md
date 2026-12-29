# Palette sign-off checklist

The public operation `index.run(request)` summarizes one repository's review
journal. The assigned list contains distinct member names in display order.
Events for other names are legal. The requested edition and all journal
editions are positive integers. Each event has a unique positive integer
`stamp`. Storage order has no significance. Names are lowercase letters.

Every event records a member name in `by` and an origin of `person` or
`automatic`. Automatic bookkeeping may carry the same member name as a
person. Only personal responses for this edition count. Other origins and
other editions never replace a personal response.

A member's latest qualifying event by stamp determines the response.
`accept` records a sign-off. `withdraw` cancels it. A member with no
qualifying event has no sign-off. Return the names with current sign-offs
as an array in assignment order. Leave the request unchanged.
