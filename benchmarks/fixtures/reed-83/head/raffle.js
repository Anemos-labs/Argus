"use strict";

const { hand } = require("./hand");
const { order } = require("./order");

function draw(tickets, count) {
  return hand(order(tickets), count);
}

module.exports = { draw };
