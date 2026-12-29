"use strict";

// The printed diary has just the folio number and the public title.
function line(entry) {
  return { ...entry, title: entry.title.trim() };
}

module.exports = { line };
