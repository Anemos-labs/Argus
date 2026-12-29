'use strict';

function approvals(assigned, events) {
  return assigned.filter(name => {
    const votes = events.filter(row => row.by === name);
    votes.sort((one, two) => two.stamp - one.stamp);
    return votes[0]?.vote === 'accept';
  });
}

module.exports = { approvals };
