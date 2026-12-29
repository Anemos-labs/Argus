'use strict';

// Show language copy beside regional copy even when the card uses a house title.
function columns(titles) {
  return [titles.language, titles.exact].map(value => value ?? '');
}

module.exports = { columns };
