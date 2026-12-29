"use strict";

const { isDeepStrictEqual } = require("node:util");
const { press } = require("./press");

let total = 0;
let failed = 0;
for (const title of ["", " Iris ", "Lily", " Daisy"]) {
  for (const note of ["", "hatch", "blue"]) {
    const drafts = [{ title, note }, { title: "Oak", note: "brown" }];
    const expected = [{ folio: 1, title: title.trim() }, { folio: 2, title: "Oak" }];
    total++;
    if (!isDeepStrictEqual(press(drafts), expected)) failed++;
  }
}
console.log(JSON.stringify({ redaction: [total, failed] }));
