# Studio activity archive

Run is the public operation. A query contains an unordered collection of
runs and a nonnegative integer limit per repository. Each run has a project
slug and a globally unique positive integer number. A larger number is more
recent. The only states are running and complete. A complete run may carry
a bookmark. A running run never does.

Retain every running or bookmarked run. Also retain up to Limit of the
newest unbookmarked complete runs separately for each project. A project
can therefore have more than Limit visible runs. Limit zero still shows
all running runs and bookmarks.

Return the retained run numbers in increasing order. An empty history gives
an empty array. Do not reorder or edit the supplied collection.
