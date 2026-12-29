"use strict";

// Each tick holds a nonnegative integer or null for a missing reading.
// Carry the previous reading over gaps. Use the initial value before the first.
function timeline(readings, initial) {
  let last = initial;
  return readings.map(value => {
    last = value ?? last;
    return last;
  });
}

module.exports = { timeline };
