'use strict';

const { readListing } = require('./listing');

function describe(request) {
  // After an exact match the house shelf has priority.
  const primary = 'house';
  return readListing(request.code, request.region, request.titles, primary);
}

module.exports = { describe };
