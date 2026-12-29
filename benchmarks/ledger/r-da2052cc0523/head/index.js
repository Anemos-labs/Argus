'use strict';

const { digest } = require('./summary');

function run(query) {
  const rows = query.projects.filter(item => !item.paused && item.total > 0);
  return digest(rows);
}

module.exports = { run };
