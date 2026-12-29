"use strict";

function register(changes) {
  const next = new Map(changes);
  const byline = name => next.get(name) ?? name;
  function artist(name) {
    while (next.has(name)) name = next.get(name);
    return name;
  }
  return { artist, byline };
}

module.exports = { register };
