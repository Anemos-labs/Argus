'use strict';

function nearest(points, volume) {
  return Math.floor((2 * points + volume) / (2 * volume));
}

function presentation(row) {
  const percent = nearest(100 * row.finished, row.total);
  return {
    card: { slug: row.slug, percent },
    points: percent * row.total,
    volume: row.total,
  };
}

module.exports = { presentation, nearest };
