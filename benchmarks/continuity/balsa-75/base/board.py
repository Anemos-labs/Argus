"""Calendar marks shared with signage and handover exports."""

from dataclasses import dataclass
from datetime import date

from panel import row


@dataclass(frozen=True)
class Marks:
    station: date
    utc: date
    index: date


def departure(route, local_time, service_day, index_day):
    marks = Marks(local_time.date(), service_day, index_day)
    return row(route, marks, local_time.strftime("%H:%M"))
