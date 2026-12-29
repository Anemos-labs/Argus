'use strict';

const { wording } = require('./wording');

function caption(code, titles) {
  const title = wording(titles.exact, titles.alternate, code);
  return [code, title].join(' | ');
}

module.exports = { caption };
