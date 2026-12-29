"""Reminder digest for all connected desks."""

from queue_view import ready


def run(query):
    due = [row for row in query["queue"] if row["due"] <= query["today"]]
    return ready(due, query["receipts"])
