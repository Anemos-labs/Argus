def override(sources, field):
    for row in sources:
        if row[field] is not None:
            return row[field]
    return None
