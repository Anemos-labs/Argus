"use strict";

function plan(route, requests, onHold) {
  const destinations = new Set(requests.map(row => row.box));
  return route.filter(code => destinations.has(code) && !onHold.has(code));
}

module.exports = { plan };
