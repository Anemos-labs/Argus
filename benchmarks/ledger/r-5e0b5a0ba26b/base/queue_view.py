from identity import matches


def ready(requests, receipts):
    pending = []
    for row in requests:
        delivered = any(
            matches(receipt, row) and receipt["day"] >= row["opened"]
            for receipt in receipts
        )
        if not delivered:
            pending.append(row["code"])
    return pending
