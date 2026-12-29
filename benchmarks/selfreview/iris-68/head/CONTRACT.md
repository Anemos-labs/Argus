# Evidence by family

For each configuration, group selected cases and all their repetitions by
fixture family. One family contributes at most one observation per outcome.
Exclude a family from that outcome until every selected observation has a
final successful attempt. A success on retry completes the observation.

Among complete families, any false positive or miss in any round marks
the family affected. Summarize all cases, regression misses and clean
control alarms separately. Incomplete families still count as selected.
