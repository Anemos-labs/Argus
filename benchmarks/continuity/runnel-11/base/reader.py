from payload import attachment


def present(code, bundle):
    return {
        "code": code,
        "revision": bundle.selected,
        "attachment": attachment(bundle.items[bundle.selected]),
    }
