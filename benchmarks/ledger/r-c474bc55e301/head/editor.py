"""The settings editor groups changes by the layer that was touched."""


def edited_sections(layers):
    sections = (("group", layers.group), ("repository", layers.repository))
    return [name for name, row in sections if any(v is not None for v in row.values())]
