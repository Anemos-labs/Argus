"use strict";

const { current } = require("./roster");
const { accepts } = require("./notices");

function select(batch) {
  const people = current(batch.residents);
  return batch.addresses.filter(address => {
    const home = people.filter(person => person.box === address);
    return accepts(home, batch.invited);
  });
}

module.exports = { select };
