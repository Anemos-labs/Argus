# Weekly completion board

The sole public operation `index.run(query)` receives up to 20 repository
rows in display order. Each row contains a unique lowercase slug, a boolean
paused flag, an integer total from 0 through 100 and an integer finished
count from 0 through that total.

Only unpaused repositories with positive totals contribute. Return a cards
array in display order with the slug and integer percent for each contributor.
Also return a single integer percent for the whole portfolio. Calculate the
portfolio percent from the combined finished counts divided by the combined
totals. Multiply each fraction by 100 and round to the nearest integer,
with exact halves rounded upward. With no contributors return an empty
cards array and null for the portfolio percent. Keep the input unchanged.
