"use strict";

const { isDeepStrictEqual } = require("node:util");
const { hand } = require("./hand");
const { order } = require("./order");

let comparisons = 0;
let unordered = 0;
let selections = 0;
let short = 0;
for (const a of [1, 2, 10, 11, 21]) {
  for (const b of [1, 2, 10, 11, 21]) {
    const tickets = [a, b];
    comparisons++;
    if (!isDeepStrictEqual(order(tickets), [Math.min(a, b), Math.max(a, b)])) unordered++;
    for (const count of [1, 2, 3]) {
      selections++;
      if (!isDeepStrictEqual(hand(tickets, count), count === 1 ? [a] : [a, b])) short++;
    }
  }
}
console.log(JSON.stringify({
  "numeric-order": [comparisons, unordered],
  "batch-size": [selections, short],
}));
