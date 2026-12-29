"""The update preview highlights the highest available number."""


def corrections(bundle):
    latest = bundle.items[max(bundle.items)]
    return latest["file"], latest["pages"]
