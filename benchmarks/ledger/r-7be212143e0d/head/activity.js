'use strict';

// The activity display includes automatic entries credited to each member.
function lastActivity(name, events) {
  const stamps = events.filter(row => row.by === name).map(row => row.stamp);
  return stamps.length ? Math.max(...stamps) : null;
}

module.exports = { lastActivity };
