'use strict';

const { sum } = require('./packets');

function totals(slug, deliveries) {
  const rows = deliveries.filter(row => row.slug === slug);
  return {
    slug,
    opened: sum(rows.filter(row => row.counter === 'opened')),
    finished: sum(rows.filter(row => row.counter === 'finished')),
  };
}

module.exports = { totals };
