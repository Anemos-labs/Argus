'use strict';

// The histogram uses the same whole-number percentages printed on cards.
function bins(cards) {
  const histogram = new Map();
  for (const card of cards) {
    const band = Math.floor(card.percent / 10);
    histogram.set(band, (histogram.get(band) ?? 0) + 1);
  }
  return histogram;
}

module.exports = { bins };
