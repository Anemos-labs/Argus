from intake import documents
from release import Publication


def select(request):
    issue = Publication(documents(request["receipts"]), request["medium"])
    return [p["id"] for p in request["plates"] if issue.clears(p)]
