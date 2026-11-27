'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const L = require('./console.logic.js');

test('requests: me, lists, get', () => {
  assert.deepEqual(L.meRequest(), { method: 'GET', path: '/v1/me', body: null });
  assert.equal(L.pendingRequest().path, '/v1/interventions?status=pending_approval');
  assert.equal(L.reportsRequest().path, '/v1/reports?acked=false');
  assert.equal(L.historyRequest('executed').path, '/v1/interventions?status=executed');
  assert.equal(L.getRequest('a/b').path, '/v1/interventions/a%2Fb');
});

test('decision and ack bodies are exactly {note}', () => {
  assert.deepEqual(L.decisionRequest('approve', 'x1', 'ok'), { method: 'POST', path: '/v1/interventions/x1/approve', body: { note: 'ok' } });
  assert.deepEqual(L.decisionRequest('reject', 'x1', 'no'), { method: 'POST', path: '/v1/interventions/x1/reject', body: { note: 'no' } });
  assert.deepEqual(L.decisionRequest('approve', 'x1', undefined).body, { note: '' });
  assert.deepEqual(L.ackRequest('r1', 'seen'), { method: 'POST', path: '/v1/reports/r1/ack', body: { note: 'seen' } });
  assert.deepEqual(Object.keys(L.ackRequest('r1', '').body), ['note']);
});

test('only reject needs a non-blank note', () => {
  assert.notEqual(L.noteError('reject', ''), '');
  assert.notEqual(L.noteError('reject', '   \n'), '');
  assert.equal(L.noteError('reject', 'not now'), '');
  assert.equal(L.noteError('approve', ''), '');
});

test('result labels branch on status', () => {
  assert.equal(L.resultLabel('executed', 'done'), 'executed');
  assert.equal(L.resultLabel('refused', 'state changed'), 'refused: state changed');
  assert.equal(L.resultLabel('failed', 'boom'), 'failed: boom');
  assert.equal(L.resultLabel('expired', ''), 'expired');
});

test('error labels use the JSON error or the status', () => {
  assert.equal(L.errorLabel(409, { error: 'intervention is not pending' }), 'intervention is not pending');
  assert.equal(L.errorLabel(500, null), 'request failed (500)');
  assert.equal(L.errorLabel(502, { error: '' }), 'request failed (502)');
});

test('formatting is null-safe', () => {
  assert.equal(L.pairs(null), null);
  assert.equal(L.pairs([1]), null);
  assert.deepEqual(L.pairs({ b: 'x', a: 2 }), [['a', '2'], ['b', 'x']]);
  assert.equal(L.formatArgs(null), 'none');
  assert.equal(L.formatArgs({ a: 1 }), '{\n  "a": 1\n}');
  assert.equal(L.items(null), null);
  assert.equal(L.items([]), null);
  assert.deepEqual(L.items(['a', 1]), ['a', '1']);
});

test('oldest first without changing the input', () => {
  const list = [{ id: 'b', created_at: '2026-01-02T00:00:00Z' }, { id: 'a', created_at: '2026-01-01T00:00:00Z' }];
  assert.deepEqual(L.oldestFirst(list).map((x) => x.id), ['a', 'b']);
  assert.equal(list[0].id, 'b');
  assert.deepEqual(L.oldestFirst(null), []);
});

test('statuses, role and polling', () => {
  assert.equal(L.STATUSES.length, 7);
  assert.ok(L.STATUSES.includes('pending_approval'));
  assert.equal(L.readOnly('agent'), true);
  assert.equal(L.readOnly('person'), false);
  assert.equal(L.shouldPoll({ signedIn: true, confirmOpen: false, hidden: false }), true);
  assert.equal(L.shouldPoll({ signedIn: true, confirmOpen: true, hidden: false }), false);
  assert.equal(L.shouldPoll({ signedIn: true, confirmOpen: false, hidden: true }), false);
  assert.equal(L.shouldPoll({ signedIn: false, confirmOpen: false, hidden: false }), false);
  assert.equal(L.clock(new Date(2026, 0, 1, 9, 5, 7)), '09:05:07');
});
