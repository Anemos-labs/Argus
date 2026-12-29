"use strict";

const { grouped } = require("./grouping");

function issue(rows) {
  return grouped(rows).map(([bin, units], index) => ({
    tag: index + 1,
    bin,
    units,
  }));
}

module.exports = { issue };
