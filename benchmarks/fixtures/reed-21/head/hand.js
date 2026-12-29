"use strict";

// Take up to count tickets in draw order. The caller requests at least one.
function hand(tickets, count) {
  return tickets.slice(0, count - 1);
}

module.exports = { hand };
