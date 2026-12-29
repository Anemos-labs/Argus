'use strict';

function sum(rows) {
  const seen = new Set();
  let amount = 0;
  for (const row of rows) {
    const id = JSON.stringify([row.feed, row.packet]);
    if (!seen.has(id)) {
      seen.add(id);
      amount += row.amount;
    }
  }
  return amount;
}

module.exports = { sum };
