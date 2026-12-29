'use strict';

function accumulate(repositories, rows) {
  const result = repositories.map(slug => ({ slug, opened: 0, finished: 0 }));
  const index = new Map(result.map(row => [row.slug, row]));
  for (const row of rows) {
    const totals = index.get(row.slug);
    if (totals) totals[row.counter] += row.amount;
  }
  return result;
}

module.exports = { accumulate };
