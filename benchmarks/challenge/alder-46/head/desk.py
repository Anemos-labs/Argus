from intake import proof_desk


def queue_label(plates):
    # All drafts here have already passed through intake.
    return f"Proofs {len(proof_desk(plates))}"
