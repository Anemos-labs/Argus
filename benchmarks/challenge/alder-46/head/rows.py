def relevant(forms, destination):
    """Keep the original form type for the intake desk."""
    for form in forms:
        if form[2] in ("both", destination):
            yield form
