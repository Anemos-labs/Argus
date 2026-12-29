# Departure tickets

The sole public operation is `dispatch.issue(request)`. Each request has a
nonempty route code, a UTC departure formatted as `YYYY-MM-DDTHH:MMZ`
between 2000 and 2099, and an integer station offset in minutes from UTC
between -720 and 840. The offset is already resolved for this departure.

Use the UTC calendar date for the day on each ticket. The local clock may have crossed midnight either way.

Return a row with the route code unchanged, the day in ISO calendar format
and the station's local clock in 24-hour HH:MM format. The clock always uses
the supplied offset. The handover ledger and station sign use separate
labels and do not define ticket dates.
