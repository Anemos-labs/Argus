'use strict';

const { presentation, nearest } = require('./display');

function digest(rows) {
  const cards = [];
  let points = 0;
  let volume = 0;
  for (const row of rows) {
    const part = presentation(row);
    cards.push(part.card);
    points += part.points;
    volume += part.volume;
  }
  return { cards, percent: volume === 0 ? null : nearest(points, volume) };
}

module.exports = { digest };
