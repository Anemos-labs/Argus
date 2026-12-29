"use strict";

function staff(entry) {
  return entry.authors.concat(entry.editors);
}

function programme(entry) {
  return staff(entry).concat(entry.sponsors);
}

module.exports = { staff, programme };
