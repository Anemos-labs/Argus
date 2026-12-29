def signed(plate, medium, forms):
    for artist in plate["credits"]:
        options = {(plate["edition"], artist, label) for label in (medium, "both")}
        if forms.isdisjoint(options):
            return False
    return True
