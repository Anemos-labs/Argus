"use strict";

const { stopCount } = require("./roster");

const line = batch => "Stops " + stopCount(batch.addresses);

module.exports = { line };
