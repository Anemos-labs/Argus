"use strict";

const { staff } = require("./credits");

function available(reader, entry, book) {
  return staff(entry).every(who => book.artist(who) !== book.artist(reader));
}

module.exports = { available };
