"use strict";

const { catalog } = require("./catalog");

// Stops with no matching exhibit keep their place as undefined.
function route(rows, stops) {
  const lookup = catalog(rows);
  return stops.map(lookup);
}

module.exports = { route };
