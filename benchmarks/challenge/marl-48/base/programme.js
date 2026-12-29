"use strict";

const { programme } = require("./credits");

function card(entry, book) {
  return programme(entry).map(name => book.byline(name)).join(", ");
}

module.exports = { card };
