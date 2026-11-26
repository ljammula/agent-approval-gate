'use strict';
const test = require('node:test');
const assert = require('node:assert');
const L = require('./page.logic.js');

const traces = {
  without: { steps: [{ n: 1 }], outcome: 'bad' },
  with: { steps: [{ n: 1 }, { n: 2 }, { n: 3 }], outcome: 'good' }
};

test('step clamping stays inside the trace', () => {
  assert.strictEqual(L.clampStep(-3, 3), 0);
  assert.strictEqual(L.clampStep(9, 3), 2);
  assert.strictEqual(L.clampStep(1, 0), 0);
  assert.strictEqual(L.moveStep(2, 1, 3), 2);
  assert.strictEqual(L.moveStep(0, -1, 3), 0);
});

test('both sides step in sync over the longer trace', () => {
  assert.strictEqual(L.syncTotal(traces), 3);
  assert.strictEqual(L.sideAt(traces.with, 2).kind, 'step');
  const short = L.sideAt(traces.without, 2);
  assert.strictEqual(short.kind, 'done');
  assert.strictEqual(short.outcome, 'bad');
  assert.strictEqual(L.syncTotal(null), 0);
});

test('check scoring marks the one correct option', () => {
  const check = { options: [{ correct: false }, { correct: true }, { correct: false }] };
  assert.deepStrictEqual(L.scoreCheck(check, 1), { correct: true, correctIndex: 1 });
  assert.deepStrictEqual(L.scoreCheck(check, 0), { correct: false, correctIndex: 1 });
});

function memoryStorage() {
  const m = new Map();
  return { getItem: (k) => (m.has(k) ? m.get(k) : null), setItem: (k, v) => m.set(k, v), removeItem: (k) => m.delete(k) };
}

test('progress saves and loads under the versioned key', () => {
  const s = memoryStorage();
  const a = L.createStore(() => s);
  a.load();
  L.recordStep(a.get(), 'u', 2);
  L.recordCheck(a.get(), 'u', 0, 1);
  L.recordPitch(a.get(), 'u', 'text', [true, false]);
  L.setLastUnit(a.get(), 'u');
  a.save();
  assert.ok(s.getItem('aag.learn.v1'));
  const b = L.createStore(() => s);
  const got = b.load();
  assert.strictEqual(got.lastUnit, 'u');
  assert.strictEqual(got.units.u.stepped, 3);
  assert.deepStrictEqual(got.units.u.checks, { 0: 1 });
  assert.strictEqual(got.units.u.pitchText, 'text');
  assert.deepStrictEqual(got.units.u.pitchRating, [true, false]);
  assert.strictEqual(b.saved(), true);
});

test('stepped never goes backwards and reset clears storage', () => {
  const s = memoryStorage();
  const a = L.createStore(() => s);
  a.load();
  L.recordStep(a.get(), 'u', 3);
  L.recordStep(a.get(), 'u', 1);
  assert.strictEqual(a.get().units.u.stepped, 4);
  a.save();
  a.reset();
  assert.strictEqual(s.getItem('aag.learn.v1'), null);
  assert.deepStrictEqual(a.get(), L.emptyProgress());
});

test('storage that throws falls back to memory and flags not saved once', () => {
  const boom = () => { throw new Error('blocked'); };
  const a = L.createStore(boom);
  assert.deepStrictEqual(a.load(), L.emptyProgress());
  L.recordStep(a.get(), 'u', 0);
  a.save();
  assert.strictEqual(a.get().units.u.stepped, 1);
  assert.strictEqual(a.saved(), false);
  assert.strictEqual(a.takeNotice(), true);
  assert.strictEqual(a.takeNotice(), false);
  assert.doesNotThrow(() => a.reset());
});

test('corrupt stored data is ignored', () => {
  const s = memoryStorage();
  s.setItem('aag.learn.v1', '{not json');
  const a = L.createStore(() => s);
  assert.deepStrictEqual(a.load(), L.emptyProgress());
  assert.strictEqual(a.saved(), false);
});

test('path unlock is advisory and names what to start with', () => {
  const paths = [
    { id: 'f', title: 'Foundations', units: ['a', 'b'], requires: [] },
    { id: 'c', title: 'Control', units: ['x'], requires: ['f'] },
    { id: 'z', title: 'Choosing', units: [], requires: ['f', 'c'] }
  ];
  const meta = { a: { id: 'a', steps: 2, checks: 1 }, b: { id: 'b', steps: 0, checks: 1 }, x: { id: 'x', steps: 0, checks: 1 } };
  const p = L.emptyProgress();
  assert.deepStrictEqual(L.pathUnlock(paths[0], paths, meta, p), { unlocked: true, start: [] });
  assert.deepStrictEqual(L.pathUnlock(paths[1], paths, meta, p), { unlocked: false, start: ['Foundations'] });
  L.recordStep(p, 'a', 1); L.recordCheck(p, 'a', 0, 0); L.recordCheck(p, 'b', 0, 0);
  assert.deepStrictEqual(L.pathDone(paths[0], meta, p), { done: 2, total: 2, complete: true });
  assert.strictEqual(L.pathUnlock(paths[1], paths, meta, p).unlocked, true);
  assert.deepStrictEqual(L.pathUnlock(paths[2], paths, meta, p).start, ['Control']);
});

test('parseHash returns a known id, or null for anything else', () => {
  const known = ['routing', 'choosing'];
  assert.strictEqual(L.parseHash('#routing', known), 'routing');
  assert.strictEqual(L.parseHash('#choosing', known), 'choosing');
  assert.strictEqual(L.parseHash('', known), null);
  assert.strictEqual(L.parseHash('#nope', known), null);
  assert.strictEqual(L.parseHash('#%E0%A4%A', known), null);
  assert.strictEqual(L.parseHash('#%', known), null);
});

test('parseHash never matches prototype property names', () => {
  const known = ['routing'];
  assert.strictEqual(L.parseHash('#constructor', known), null);
  assert.strictEqual(L.parseHash('#toString', known), null);
  assert.strictEqual(L.parseHash('#__proto__', known), null);
  assert.strictEqual(L.parseHash('#hasOwnProperty', known), null);
  const map = Object.create(null);
  map.routing = true;
  assert.strictEqual(L.parseHash('#routing', map), 'routing');
  assert.strictEqual(L.parseHash('#constructor', {}), null);
});

test('progress maps have no prototype', () => {
  assert.strictEqual(Object.getPrototypeOf(L.emptyProgress().units), null);
  const p = L.emptyProgress();
  assert.strictEqual(L.unitDone(p, { id: 'constructor', steps: 0, checks: 0 }), false);
  assert.strictEqual(L.unitDone(p, { id: 'toString', steps: 0, checks: 0 }), false);
});

test('a stored unit entry is normalised, unknown ids dropped', () => {
  const s = memoryStorage();
  s.setItem('aag.learn.v1', JSON.stringify({ units: {
    routing: {},
    tool_use: { stepped: 'x', checks: [1], firstChecks: { 0: 2 }, pitchRating: 'no', pitchText: 7 },
    ghost: { stepped: 3 },
    constructor: { stepped: 1 },
    memory: null
  }, lastUnit: 'ghost' }));
  const a = L.createStore(() => s, ['routing', 'tool_use', 'memory']);
  const got = a.load();
  assert.deepStrictEqual(Object.keys(got.units).sort(), ['memory', 'routing', 'tool_use']);
  assert.deepStrictEqual(Object.assign({}, got.units.routing), { stepped: 0, checks: {}, firstChecks: {}, pitchRating: [], pitchText: '' });
  assert.strictEqual(got.units.tool_use.stepped, 0);
  assert.deepStrictEqual(got.units.tool_use.checks, {});
  assert.deepStrictEqual(got.units.tool_use.firstChecks, { 0: 2 });
  assert.deepStrictEqual(got.units.tool_use.pitchRating, []);
  assert.strictEqual(got.units.tool_use.pitchText, '');
  assert.strictEqual(got.lastUnit, null);
  assert.doesNotThrow(() => L.recordStep(got, 'routing', 1));
  assert.strictEqual(got.units.routing.stepped, 2);
});

test('firstChecks keeps the first answer while checks follows the latest', () => {
  const p = L.emptyProgress();
  L.recordCheck(p, 'u', 0, 2);
  L.recordCheck(p, 'u', 0, 1);
  assert.deepStrictEqual(p.units.u.checks, { 0: 1 });
  assert.deepStrictEqual(p.units.u.firstChecks, { 0: 2 });
  const check = { options: [{ correct: false }, { correct: true }, { correct: false }] };
  assert.strictEqual(L.firstTry(p, 'u', 0, check), 'wrong');
  L.recordCheck(p, 'u', 1, 1);
  assert.strictEqual(L.firstTry(p, 'u', 1, check), 'right');
  assert.strictEqual(L.firstTry(p, 'u', 2, check), null);
  assert.strictEqual(L.firstTry(p, 'other', 0, check), null);
});

test('a unit is done only when every check index is answered', () => {
  const p = L.emptyProgress();
  const meta = { id: 'u', steps: 0, checks: 2 };
  L.recordCheck(p, 'u', 0, 0);
  assert.strictEqual(L.unitDone(p, meta), false);
  L.recordCheck(p, 'u', 5, 0);
  assert.strictEqual(L.unitDone(p, meta), false);
  L.recordCheck(p, 'u', 1, 0);
  assert.strictEqual(L.unitDone(p, meta), true);
});

test('marksFor picks the current step mark on each side', () => {
  const t = {
    without: { steps: [{ mark: '[1 a]' }, {}] },
    with: { steps: [{ mark: '[1 b]' }, { mark: '[2 b]' }] }
  };
  assert.deepStrictEqual(L.marksFor(t, 0), { without: '[1 a]', with: '[1 b]' });
  assert.deepStrictEqual(L.marksFor(t, 1), { without: '', with: '[2 b]' });
  assert.deepStrictEqual(L.marksFor(t, 2), { without: '', with: '' });
  assert.deepStrictEqual(L.marksFor(null, 0), { without: '', with: '' });
});

test('splitLine marks only whole bracketed tokens', () => {
  const marks = { without: '[3 decide]', with: '[1 go]' };
  assert.deepStrictEqual(L.splitLine('a --> [3 decide] --> b', marks), [
    { text: 'a --> ', side: '' }, { text: '[3 decide]', side: 'without' }, { text: ' --> b', side: '' }]);
  assert.deepStrictEqual(L.splitLine('[13 decide] [3 decide extra] 3 decide', marks), [
    { text: '[13 decide] [3 decide extra] 3 decide', side: '' }]);
  assert.deepStrictEqual(L.splitLine('[1 go] [3 decide]', marks), [
    { text: '[1 go]', side: 'with' }, { text: ' ', side: '' }, { text: '[3 decide]', side: 'without' }]);
  assert.deepStrictEqual(L.splitLine('[1 go]', { without: '[1 go]', with: '[1 go]' }), [{ text: '[1 go]', side: 'both' }]);
  assert.deepStrictEqual(L.splitLine('plain', { without: '', with: '' }), [{ text: 'plain', side: '' }]);
});
