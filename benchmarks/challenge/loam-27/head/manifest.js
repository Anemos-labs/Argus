"use strict";

const { stopCount } = require("./roster");

function line(batch) {
  // The driver's overview includes every box.
  return "Stops " + String(stopCount(batch.addresses));
}

module.exports = { line };
