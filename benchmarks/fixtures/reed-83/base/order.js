"use strict";

// Return a new array of positive integer ticket numbers, lowest number first.
function order(tickets) {
  const copy = tickets.slice();
  copy.sort((left, right) => left - right);
  return copy;
}

module.exports = { order };
