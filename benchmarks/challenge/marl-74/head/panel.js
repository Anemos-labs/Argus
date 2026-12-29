"use strict";

const { exclusions } = require("./indexing");

function assignments(entries, book) {
  const rows = entries.map(entry => ({
    id: entry.id,
    group: entry.group,
    blocked: exclusions(entry, book),
  }));
  return {
    forReader(artist, groups) {
      return rows.filter(row => groups.has(row.group) && !row.blocked.has(artist))
        .map(row => row.id);
    },
  };
}

module.exports = { assignments };
