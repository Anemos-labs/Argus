"use strict";

// The printed diary has just the folio number and the public title.
function line(entry) {
  return { folio: entry.folio, title: entry.title.trim() };
}

module.exports = { line };
