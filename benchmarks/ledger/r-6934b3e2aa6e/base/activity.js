'use strict';

// The activity widget counts packets that mention a repository at least once.
function mentions(slug, rows) {
  const packets = rows.filter(item => item.slug === slug)
    .map(item => JSON.stringify([item.feed, item.packet]));
  return new Set(packets).size;
}

module.exports = { mentions };
