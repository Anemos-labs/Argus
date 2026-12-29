'use strict';

const { percent } = require('./display');

function card(row) {
  return { slug: row.slug, percent: percent(row.finished, row.total) };
}

function portfolio(rows) {
  let finished = 0;
  let total = 0;
  for (const row of rows) {
    finished += row.finished;
    total += row.total;
  }
  return total ? percent(finished, total) : null;
}

module.exports = { card, portfolio };
