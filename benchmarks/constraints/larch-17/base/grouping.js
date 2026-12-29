"use strict";

// Keep first appearance order for bin codes "2", "10" and "A".
// Each of the 0–4 scanner rows contains an integer number of units from 0 to 2.
function grouped(rows) {
  const totals = new Map();
  for (const { bin, units } of rows) {
    totals.set(bin, (totals.get(bin) ?? 0) + units);
  }
  return Array.from(totals);
}

module.exports = { grouped };
