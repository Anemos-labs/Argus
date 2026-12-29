'use strict';

const { caption } = require('./caption');

function render(code, titles) {
  return {
    caption: caption(code, titles),
    regional: titles.exact !== null,
  };
}

module.exports = { render };
