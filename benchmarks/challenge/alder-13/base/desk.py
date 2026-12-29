from intake import proof_desk


def queue_label(plates):
    return "Proofs " + str(len(proof_desk(plates)))
