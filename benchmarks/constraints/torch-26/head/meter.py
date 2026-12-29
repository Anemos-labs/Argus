from fader import adjust


def meter_slot(level, step):
    """Map the adjusted level to an LED index from 0 to 15."""
    return adjust(level, step) + 8
