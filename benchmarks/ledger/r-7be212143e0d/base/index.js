'use strict';

const { personal } = require('./journal');
const { approvals } = require('./checklist');

function run(request) {
  const events = personal(request.events, request.assigned, request.edition);
  return approvals(request.assigned, events);
}

module.exports = { run };
