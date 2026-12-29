"use strict";

// Price and rate are integer Numbers in 0–127 and 0–100 respectively.
// The deposit is in whole cents, nearest cent with half cents rounded up.
function deposit(cents, percent) {
  const scaled = cents * percent;
  const whole = Math.floor(scaled / 100);
  return whole + (scaled % 100 >= 50 ? 1 : 0);
}

module.exports = { deposit };
