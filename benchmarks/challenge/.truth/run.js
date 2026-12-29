"use strict";

const { readFileSync } = require("node:fs");
const { deepStrictEqual } = require("node:assert");
const { select } = require("./app");

const requests = JSON.parse(readFileSync(0, "utf8"));
const before = structuredClone(requests);
const results = requests.map(payload => select(payload));
deepStrictEqual(requests, before);
process.stdout.write(JSON.stringify(results));
