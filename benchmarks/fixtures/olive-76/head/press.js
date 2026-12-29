"use strict";

const { line } = require("./diary");

// Notes on a draft are pencil marks for the illustrator only.
function press(drafts) {
  return drafts.map((draft, i) => line({
    folio: i + 1,
    title: draft.title,
    note: draft.note,
  }));
}

module.exports = { press };
