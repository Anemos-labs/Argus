'use strict';

const { render } = require('./sheet');

function prepare(code, exact, alternates, primary) {
  const secondary = primary === 'house' ? 'language' : 'house';
  const alternate = alternates[primary] ?? alternates[secondary];
  return render(code, { ...alternates, exact, alternate });
}

module.exports = { prepare };
