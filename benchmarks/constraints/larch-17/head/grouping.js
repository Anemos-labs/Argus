"use strict";

// Keep first appearance order for bin codes "2", "10" and "A".
// Each of the 0–4 scanner rows contains an integer number of units from 0 to 2.
function grouped(rows) {
  const totals = Object.create(null);
  for (const { bin, units } of rows) {
    totals[bin] = (totals[bin] ?? 0) + units;
  }
  const bins = [...new Set(rows.map(row => row.bin))];
  return bins.map(bin => [bin, totals[bin]]);
}

module.exports = { grouped };
