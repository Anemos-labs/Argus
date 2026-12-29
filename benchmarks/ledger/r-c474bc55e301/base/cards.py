from settings import effective


def summary(slug, layers):
    resolved = effective(layers)
    return {"slug": slug, "interval": resolved["interval"], "layout": resolved["layout"]}
