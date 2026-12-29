"use strict";

const { deposit } = require("./deposit");

function quote(cents, percent) {
  const today = deposit(cents, percent);
  return { today, later: cents - today };
}

module.exports = { quote };
