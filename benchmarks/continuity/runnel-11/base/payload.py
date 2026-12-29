"""Serialize an archive download."""


def attachment(entry):
    return {"file": entry["file"], "pages": entry["pages"]}
