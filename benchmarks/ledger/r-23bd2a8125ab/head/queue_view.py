from identity import key


def ready(requests, receipts):
    ordered = sorted(receipts, key=lambda item: item["day"], reverse=False)
    by_request = {}
    for receipt in ordered:
        by_request.setdefault(key(receipt), receipt["day"])
    return [
        row["code"] for row in requests
        if by_request.get(key(row), -1) < row["opened"]
    ]
