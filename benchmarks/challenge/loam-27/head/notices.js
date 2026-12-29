"use strict";

function addressed(roster, guestList) {
  return roster.filter(row => row.subscribed && guestList.has(row.name));
}

function pauses(roster) {
  return new Set(roster.filter(row => row.quiet).map(row => row.box));
}

module.exports = { addressed, pauses };
