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
  assert.equal(L.formatArgs(null), 'no arguments');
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

test('history is newest first and a full list says older items are hidden', () => {
  const list = [{ id: 'a', created_at: '2026-01-01T00:00:01Z' }, { id: 'b', created_at: '2026-01-01T00:00:03Z' }, { id: 'c', created_at: '2026-01-01T00:00:02Z' }];
  assert.deepEqual(L.newestFirst(list).map((x) => x.id), ['b', 'c', 'a']);
  assert.equal(L.capNotice(new Array(199).fill({})), '');
  assert.equal(L.capNotice(new Array(200).fill({})), 'showing the newest 200; older ones are not shown');
  assert.equal(L.capNotice(null), '');
});

test('a lost decision is settled only once the server no longer has it pending', () => {
  assert.equal(L.settled({ status: 'pending_approval', decided_by: '' }), false);
  assert.equal(L.settled({ status: '' }), false);
  assert.equal(L.settled(null), false);
  assert.equal(L.settled({ status: 'executed', decided_by: 'p1' }), true);
  assert.equal(L.settled({ status: 'rejected', decided_by: 'p1' }), true);
  const running = { status: 'pending_approval', decided_by: 'p1' };
  assert.equal(L.settled(running), true);
  assert.equal(L.claimed(running), true);
  assert.equal(L.stateLabel(running), 'being carried out (decided by p1)');
  assert.equal(L.stateLabel({ status: 'refused', outcome: 'already off' }), 'refused: already off');
});

test('a /v1/me answer must name an id and a known role', () => {
  assert.equal(L.principal({ id: 'p1', role: 'person' }), true);
  assert.equal(L.principal({ id: 'a1', role: 'agent' }), true);
  assert.equal(L.principal({ id: '', role: 'person' }), false);
  assert.equal(L.principal({ id: 'x', role: 'admin' }), false);
  assert.equal(L.principal({ status: 'ok' }), false);
  assert.equal(L.principal(null), false);
});

test('the refused label names the outcome the gate gave', () => {
  const outcome = 'refunded_cents: expected "0", found "1800"';
  assert.equal(L.resultLabel('refused', outcome), 'refused: ' + outcome);
  assert.deepEqual(L.resultParts('refused', outcome), { status: 'refused', detail: outcome });
  assert.deepEqual(L.resultParts('executed', 'done'), { status: 'executed', detail: '' });
  assert.deepEqual(L.stateParts({ status: 'refused', outcome }), { status: 'refused', detail: outcome });
  assert.deepEqual(L.stateParts({ status: 'pending_approval', decided_by: 'p1' }), { status: 'pending_approval', detail: 'being carried out (decided by p1)' });
});

test('statuses read as words and take a badge class', () => {
  assert.equal(L.statusWord('pending_approval'), 'pending approval');
  assert.equal(L.statusWord('executed'), 'executed');
  assert.equal(L.badgeClass('executed'), 'badge-good');
  assert.equal(L.badgeClass('refused'), 'badge-bad');
  assert.equal(L.badgeClass('failed'), 'badge-bad');
  for (const s of ['rejected', 'denied', 'expired', 'unknown']) { assert.equal(L.badgeClass(s), 'badge-muted'); }
  assert.equal(L.badgeClass('pending_approval'), 'badge-warn');
  for (const s of L.STATUSES) { assert.match(L.badgeClass(s), /^badge-/); }
  assert.ok(L.STATUSES.includes(L.DEFAULT_HISTORY));
});

test('times are humanised against the now they are given', () => {
  const now = Date.parse('2026-01-01T12:00:00Z');
  assert.equal(L.ago('2026-01-01T11:57:00Z', now), '3 min ago');
  assert.equal(L.ago('2026-01-01T11:59:30Z', now), 'just now');
  assert.equal(L.ago('2026-01-01T12:00:05Z', new Date(now)), 'just now');
  assert.equal(L.ago('2026-01-01T09:00:00Z', now), '3 hours ago');
  assert.equal(L.ago('2025-12-30T12:00:00Z', now), '2 days ago');
  assert.equal(L.ago('not a time', now), '');
  assert.equal(L.expiresIn('2026-01-01T12:14:00Z', now), 'expires in 14 min');
  assert.equal(L.expiresIn('2026-01-01T12:00:20Z', now), 'expires in under 1 min');
  assert.equal(L.expiresIn('2026-01-01T13:00:00Z', now), 'expires in 1 hour');
  assert.equal(L.expiresIn('2026-01-01T12:00:00Z', now), 'expired');
  assert.equal(L.expiresIn('2026-01-01T11:00:00Z', now), 'expired');
  assert.equal(L.expiresIn(null, now), '');
  assert.equal(L.ago('2026-01-01T11:57:00Z', undefined), '');
  assert.equal(L.expiresIn('2026-01-01T12:14:00Z', 'soon'), '');
});

test('an empty list says why in a sentence', () => {
  assert.equal(L.emptyText('pending'), 'No proposals waiting for a person.');
  assert.equal(L.emptyText('reports'), 'No reports to acknowledge.');
  assert.equal(L.emptyText('history'), 'Nothing with this status.');
});
