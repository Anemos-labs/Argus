"use strict";

// Take up to count tickets in draw order. The caller requests at least one.
function hand(tickets, count) {
  return tickets.filter((_, index) => index < count);
}

module.exports = { hand };
