'use strict';

function unpack(deliveries) {
  const packets = new Map();
  for (const item of deliveries) {
    const source = JSON.stringify([item.feed, item.packet]);
    if (!packets.has(source)) packets.set(source, new Map());
    const line = JSON.stringify([item.slug, item.counter]);
    packets.get(source).set(line, item);
  }
  return Array.from(packets.values()).flatMap(lines => Array.from(lines.values()));
}

module.exports = { unpack };
