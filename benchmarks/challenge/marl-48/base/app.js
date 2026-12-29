"use strict";

const { register } = require("./names");
const { available } = require("./panel");

function select(batch) {
  const book = register(batch.changes);
  const chosen = [];
  for (const entry of batch.entries) {
    if (!batch.groups.includes(entry.group)) continue;
    if (available(batch.reviewer, entry, book)) chosen.push(entry.id);
  }
  return chosen;
}

module.exports = { select };
