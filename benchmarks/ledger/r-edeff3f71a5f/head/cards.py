from settings import override


def summary(slug, layers):
    sources = (layers.repository, layers.group)
    card = {"slug": slug}
    for field in ("interval", "layout"):
        value = override(sources, field)
        card[field] = layers.organization[field] if value is None else value
    return card
