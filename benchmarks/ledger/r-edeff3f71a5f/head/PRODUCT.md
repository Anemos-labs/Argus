# Folio project cards

The public operation is `report.run(query)`. It returns a card for a single
repository. Every request contains a repository slug, organization defaults,
group settings and a repository patch. Each layer contains the two keys
`interval` and `layout`. Intervals are integers from 0 through 30. Zero
means manual updates. Layout is either `list` or `tiles`.

A null field in either narrower layer inherits that field. Organization
values are always concrete. Resolve each field separately, from repository
to group to organization. A repository can choose its layout while
continuing to use the group interval, and the reverse is equally valid.

Return the repository slug, effective interval and effective layout as
`slug`, `interval` and `layout`. Do not edit the input layers.
