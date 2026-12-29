def matches(left, right):
    return all(left[name] == right[name] for name in ("installation", "slug", "number"))
