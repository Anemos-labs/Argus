"use strict";

function current(roster) {
  return roster.filter(person => person.active);
}

function stopCount(addresses) {
  return addresses.length;
}

module.exports = { current, stopCount };
