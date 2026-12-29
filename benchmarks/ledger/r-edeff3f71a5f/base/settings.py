def effective(layers):
    result = layers.organization.copy()
    for row in (layers.group, layers.repository):
        for field, value in row.items():
            if value is not None:
                result[field] = value
    return result
