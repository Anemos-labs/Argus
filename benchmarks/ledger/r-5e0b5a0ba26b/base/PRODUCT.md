# Request reminders

The only public operation is `report.run(query)`. The query has an integer
day called `today`, a queue of outstanding requests and an unordered list
of receipts. Each record has a nonempty installation name, a repository
slug and a positive integer request number. Slugs and request numbers are
local to the installation. Numbers are local to the repository. A queue
has at most one outstanding record for each full combination.

Queue records also have a unique display code, a day `opened` for the
current cycle and a day `due`. The due day is at least the opened day.
A receipt records its delivery day and can belong to a prior cycle.
No receipt or opened day is in the future. All days are nonnegative.

Return an array of display codes in queue order. A request appears once
its due day arrives unless a receipt for that exact request has been
recorded on or after the current opened day. Unrelated receipts do not
affect the result. Leave the request unchanged.
