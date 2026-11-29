'use strict';
const test = require('node:test');
const assert = require('node:assert');
const L = require('./page.logic.js');

test('a verdict label says what decided it', () => {
  const note = '(both arms passed every run; the probes had no case where the pattern could help)';
  assert.strictEqual(L.verdictLabel({ verdict: 'win', decided_by: 'cost', ceiling: false }), 'win: same decisions, lower cost');
  assert.strictEqual(L.verdictLabel({ verdict: 'loss', decided_by: 'passes', ceiling: false }), 'loss: worse decisions');
  assert.strictEqual(L.verdictLabel({ verdict: 'loss', decided_by: 'cost', ceiling: false }), 'loss: no gain, higher cost');
  assert.strictEqual(L.verdictLabel({ verdict: 'tie', decided_by: 'opposed', ceiling: false }), 'tie');
  assert.strictEqual(L.verdictLabel({ verdict: 'tie', decided_by: 'none', ceiling: true }), 'tie ' + note);
});
