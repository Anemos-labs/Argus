from intake import documents
from release import signed


def select(request):
    forms = documents(request["receipts"])
    published = []
    for plate in request["plates"]:
        if signed(plate, request["medium"], forms):
            published.append(plate["id"])
    return published
