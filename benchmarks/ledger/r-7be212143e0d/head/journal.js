'use strict';

function journalFor(events, roster, edition) {
  const included = row => roster.has(row.by) && row.origin === 'person';
  return events.filter(row => row.edition === edition && included(row))
    .sort((one, two) => two.stamp - one.stamp);
}

module.exports = { journalFor };
