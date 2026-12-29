'use strict';

const { card, portfolio } = require('./summary');

function run(query) {
  const rows = query.projects.filter(item => !item.paused && item.total > 0);
  return { cards: rows.map(card), percent: portfolio(rows) };
}

module.exports = { run };
