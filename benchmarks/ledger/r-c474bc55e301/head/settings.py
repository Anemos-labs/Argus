def override(sources, field):
    for row in sources:
        if any(value is not None for value in row.values()):
            return row[field]
    return None
