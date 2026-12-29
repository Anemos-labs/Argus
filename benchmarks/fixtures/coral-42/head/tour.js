"use strict";

const { route } = require("./route");

// Slot numbers start at one in each room. Room names are distinct strings.
function tour(rooms, stops) {
  const rows = rooms.flatMap(({room, labels}) =>
    labels.map((label, i) => ({room, slot: i + 1, label})));
  return route(rows, stops);
}

module.exports = { tour };
