# Archive downloads

The public operation `library.restore(request)` accepts a record code,
a positive integer cutoff and a list of revisions in any order. Each
revision has a record code, positive integer number, state, filename and
positive integer page count. Codes and filenames are nonempty strings.
Numbers are unique within a record. Higher numbers are newer.

Consider only sealed revisions of the requested record whose number is
at most the cutoff. Ignore drafts and withdrawn revisions.

Restore the first sealed edition of this record that falls within the request. This collection preserves the original deposit.

Return null when no revision qualifies. Otherwise return the requested
code, the selected revision number and an attachment containing the file
and page count of that same revision. The audit slip and update preview
have their own selection rules.
