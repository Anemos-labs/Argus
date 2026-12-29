"use strict";

const { programme } = require("./credits");

function card(entry, book) {
  const credits = programme(entry);
  return credits.map(book.byline).join(", ");
}

module.exports = { card };
