'use strict';

const { totals } = require('./meters');

function run(query) {
  return query.repositories.map(slug => totals(slug, query.deliveries));
}

module.exports = { run };
