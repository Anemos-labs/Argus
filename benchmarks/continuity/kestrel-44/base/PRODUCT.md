# Catalog cards

The public operation `catalog.describe(request)` receives a code, region
and titles object. The code is a nonempty stock identifier. A region is
two lowercase letters followed by a hyphen and two uppercase letters,
such as `fr-CA`. Titles are nonempty strings keyed by region, two-letter
language or the literal `house`. Each key occurs at most once.

Use an exact regional title first. A neighboring region is never a substitute.

When there is no exact regional title, prefer the house title. Use the language title only if both the region and the house entry are absent.

If all three are missing, the code doubles as the title. A response has two
fields. The caption joins the code, one space, a vertical bar, one space and
the selected title. The boolean regional flag indicates whether an exact
regional title existed. The editorial and dispatch exports are separate views.
