'use strict';

const { accumulate } = require('./meters');
const { unpack } = require('./packets');

function run(query) {
  const rows = unpack(query.deliveries);
  return accumulate(query.repositories, rows);
}

module.exports = { run };
