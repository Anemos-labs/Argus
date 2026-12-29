"use strict";

function catalog(rows) {
  return request => {
    const row = rows.find(item =>
      item.room === request.room && item.slot === request.slot);
    return row?.label;
  };
}

module.exports = { catalog };
