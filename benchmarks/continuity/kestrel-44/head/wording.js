'use strict';

function wording(titles, code) {
  return titles.exact ?? titles.language ?? titles.house ?? code;
}

module.exports = { wording };
