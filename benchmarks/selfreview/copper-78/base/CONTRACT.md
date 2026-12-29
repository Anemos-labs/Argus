# Inline review scoring

An eligible finding matches a reference when its explanation matches the
precompiled expression and its anchor overlaps the reference range in
that file. Count the largest possible one-to-one matching. Every extra
prediction contributes a false positive, including another prediction
for an already matched reference. Report duplicates as a subset of the
false positives.

Separately count text matches without the line requirement. Unproven
findings stay outside inline precision and recall. Anchors use one-based
inclusive head lines. The reporting layer supplies actionable findings.
