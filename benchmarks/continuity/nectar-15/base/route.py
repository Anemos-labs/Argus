"""Resolve the two clocks before laying out a departure."""

from datetime import timedelta

from board import departure


def itinerary(route, moment, station_minutes, index_minutes):
    station = moment + timedelta(minutes=station_minutes)
    index = moment + timedelta(minutes=index_minutes)
    return departure(route, station, moment.date(), index.date())
