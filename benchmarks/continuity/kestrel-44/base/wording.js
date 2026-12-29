'use strict';

function wording(exact, alternate, code) {
  return exact ?? alternate ?? code;
}

module.exports = { wording };
