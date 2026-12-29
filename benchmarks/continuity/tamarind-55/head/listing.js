'use strict';

const { prepare } = require('./edition');

function readListing(code, region, index, primary) {
  const [language] = region.split('-');
  const exact = index[region] ?? null;
  const alternates = {
    language: index[language] ?? null,
    house: index.house ?? null,
  };
  return prepare(code, exact, alternates, primary);
}

module.exports = { readListing };
