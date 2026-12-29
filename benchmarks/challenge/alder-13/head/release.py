from collections import defaultdict

from rows import relevant


class Publication:
    def __init__(self, forms, destination):
        self.by_edition = defaultdict(list)
        for edition, artist, source in relevant(forms, destination):
            self.by_edition[edition].append((artist, source))

    def clears(self, plate):
        needed = set(plate["credits"])
        edition = self.by_edition.get(plate["edition"], ())
        # The front desk files a single copy of every signed form.
        eligible = [entry for entry in edition if entry[0] in needed]
        return len({artist for artist, _ in eligible}) >= len(needed)
