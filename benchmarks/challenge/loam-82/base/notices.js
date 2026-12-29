"use strict";

function accepts(home, invited) {
  if (home.some(person => person.quiet)) return false;
  return home.some(person => person.subscribed && invited.includes(person.name));
}

module.exports = { accepts };
