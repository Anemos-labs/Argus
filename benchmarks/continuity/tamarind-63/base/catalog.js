'use strict';

const { readListing } = require('./listing');

function describe(request) {
  // After an exact match the language shelf has priority.
  const primary = 'language';
  return readListing(request.code, request.region, request.titles, primary);
}

module.exports = { describe };
