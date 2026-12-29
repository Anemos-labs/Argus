"use strict";

const { isDeepStrictEqual } = require("node:util");
const { timeline } = require("./timeline");

let total = 0;
let failed = 0;
const values = [null, 0, 1, 9];
for (const first of values) {
  for (const second of values) {
    for (const third of values) {
      for (const initial of [0, 7]) {
        const readings = [first, second, third];
        const expected = readings.map((_, i) =>
          readings.slice(0, i + 1).findLast(value => value !== null) ?? initial);
        total++;
        if (!isDeepStrictEqual(timeline(readings, initial), expected)) failed++;
      }
    }
  }
}
console.log(JSON.stringify({ zero: [total, failed] }));
