'use strict';

function wording(titles, code) {
  return titles.exact ?? titles.house ?? titles.language ?? code;
}

module.exports = { wording };
