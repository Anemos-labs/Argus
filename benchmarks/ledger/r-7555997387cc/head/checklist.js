'use strict';

function approvals(roster, rows) {
  const current = new Map();
  for (const row of rows) {
    if (row.vote === 'accept' && !current.has(row.by)) {
      current.set(row.by, row.vote);
    }
  }
  return Array.from(roster).filter(name => current.get(name) === 'accept');
}

module.exports = { approvals };
