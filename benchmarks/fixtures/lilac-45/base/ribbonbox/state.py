def decisions(events):
    latest = {}
    for event in events:
        previous = latest.get(event.artist)
        if previous is None or previous.version < event.version:
            latest[event.artist] = event
    return {artist: event.show for artist, event in latest.items()}
