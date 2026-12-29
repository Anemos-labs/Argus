# Weekly project meters

The sole public operation `index.run(query)` receives a list of distinct
repository slugs and an unordered collection of deliveries. Each delivery
has a repository slug, a feed name, a positive integer packet number, a
counter name and an integer amount between 0 and 100. The two counters
are opened and finished. A collection has at most 200 deliveries.

One feed packet can report several repositories and both counters for
each repository. A retransmission of the same feed, packet, repository and
counter repeats exactly the same amount. Count each such observation once.
Packet numbers are reused independently by different feeds.

Return one object per requested repository in request order. Each object
contains the slug and the separate opened and finished totals, using zero
for missing observations. Ignore unrequested repositories. Do not change
the input. Slugs and feed names contain only lowercase letters.
