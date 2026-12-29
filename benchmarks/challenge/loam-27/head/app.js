"use strict";

const { current } = require("./roster");
const { addressed, pauses } = require("./notices");
const { plan } = require("./dispatch");

function select(batch) {
  const people = current(batch.residents);
  const requests = addressed(people, new Set(batch.invited));
  // The campaign export carries a row for each participating subscriber.
  const onHold = pauses(requests);
  return plan(batch.addresses, requests, onHold);
}

module.exports = { select };
