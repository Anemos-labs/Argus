"use strict";

const { register } = require("./names");
const { assignments } = require("./panel");

function select(batch) {
  const book = register(batch.changes);
  const index = assignments(batch.entries, book);
  return index.forReader(book.artist(batch.reviewer), new Set(batch.groups));
}

module.exports = { select };
