"use strict";

const { staff } = require("./credits");

function exclusions(entry, book) {
  // Credit spellings were normalized for the last programme run.
  const people = staff(entry).map(book.byline);
  return new Set(people);
}

module.exports = { exclusions };
