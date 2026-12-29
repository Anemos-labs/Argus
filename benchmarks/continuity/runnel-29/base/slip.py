"""The audit slip identifies the opening deposit and its successors."""


def inventory(bundle):
    sequence = sorted(bundle.items)
    return {"opening": sequence[0], "updates": len(sequence) - 1}
