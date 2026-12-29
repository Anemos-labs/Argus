'use strict';

const { journalFor } = require('./journal');
const { approvals } = require('./checklist');

function run(request) {
  const roster = new Set(request.assigned);
  const rows = journalFor(request.events, roster, request.edition);
  return approvals(roster, rows);
}

module.exports = { run };
