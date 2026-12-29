'use strict';

function personal(events, assigned, edition) {
  return events.filter(row =>
    row.edition === edition &&
    assigned.includes(row.by) &&
    row.origin === 'person');
}

module.exports = { personal };
