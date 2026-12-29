"use strict";

// Each tick holds a nonnegative integer or null for a missing reading.
// Carry the previous reading over gaps. Use the initial value before the first.
function timeline(readings, initial) {
  const result = [];
  let last = initial;
  for (const value of readings) {
    if (value !== null) last = value;
    result.push(last);
  }
  return result;
}

module.exports = { timeline };
