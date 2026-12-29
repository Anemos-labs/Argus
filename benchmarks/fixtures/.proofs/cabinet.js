"use strict";

const { isDeepStrictEqual } = require("node:util");
const { tour } = require("./tour");

const rooms = [
  {room: "east", labels: ["moth", "mole"]},
  {room: "west", labels: ["lily"]},
];
let total = 0;
let failed = 0;
for (const plan of [rooms, [...rooms].reverse(), [rooms[0]], []]) {
  for (const room of ["east", "west", "north"]) {
    for (const slot of [1, 2, 3]) {
      const target = plan.find(entry => entry.room === room);
      const expected = target?.labels[slot - 1];
      total++;
      if (!isDeepStrictEqual(tour(plan, [{room, slot}]), [expected])) failed++;
    }
  }
}
console.log(JSON.stringify({ scope: [total, failed] }));
