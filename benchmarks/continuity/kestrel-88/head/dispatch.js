'use strict';

// Dispatch labels always lead with the house copy.
function dispatchTitle(code, titles) {
  return titles.house ?? titles.alternate ?? titles.exact ?? code;
}

module.exports = { dispatchTitle };
