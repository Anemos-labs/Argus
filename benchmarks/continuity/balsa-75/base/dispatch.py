"""Ticket counter entry point."""

from datetime import datetime

from route import itinerary


def issue(request):
    """The printed day belongs to the departure station."""
    moment = datetime.strptime(request["departed_utc"], "%Y-%m-%dT%H:%MZ")
    station_minutes = request["station_minutes"]
    index_minutes = station_minutes
    return itinerary(request["route"], moment, station_minutes, index_minutes)
