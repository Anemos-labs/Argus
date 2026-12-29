"""Serialize an archive download."""


def attachment(bundle):
    entry = bundle.items[max(bundle.items)]
    return {"file": entry["file"], "pages": entry["pages"]}
