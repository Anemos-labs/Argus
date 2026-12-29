'use strict';

function percent(finished, total) {
  return Math.floor((200 * finished + total) / (2 * total));
}

module.exports = { percent };
