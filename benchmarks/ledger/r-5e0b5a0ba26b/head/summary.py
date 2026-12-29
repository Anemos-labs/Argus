"""Combined volume by repository name for the portfolio chart."""


def totals(receipts):
    result = {}
    for row in receipts:
        slug = row["slug"]
        result[slug] = result.get(slug, 0) + 1
    return result
