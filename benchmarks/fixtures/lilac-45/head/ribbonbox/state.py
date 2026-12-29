def decisions(events):
    ordered = sorted(events, key=lambda event: event.version)
    return {event.artist: event.show for event in ordered}
