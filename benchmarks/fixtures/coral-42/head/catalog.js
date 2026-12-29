"use strict";

function key(row) {
  return JSON.stringify([row.room, row.slot]);
}

function catalog(rows) {
  const entries = new Map(rows.map(row => [key(row), row.label]));
  return request => entries.get(key(request));
}

module.exports = { catalog };
