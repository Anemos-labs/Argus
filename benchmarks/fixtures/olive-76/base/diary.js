"use strict";

// The printed diary has just the folio number and the public title.
function line(entry) {
  const { folio, title } = entry;
  return { folio, title: title.trim() };
}

module.exports = { line };
