// Pure logic for the learning page: step state, check scoring, progress, path unlock.
// No DOM. Works in a browser (global LearnLogic) and under node (module.exports).
(function (root) {
  'use strict';

  var KEY = 'aag.learn.v1';

  function clampStep(i, total) {
    if (!(total > 0)) { return 0; }
    var n = Math.floor(Number(i)) || 0;
    return Math.max(0, Math.min(total - 1, n));
  }

  // Both traces step together; the shared length is the longer of the two.
  function syncTotal(traces) {
    if (!traces) { return 0; }
    return Math.max(traces.without.steps.length, traces.with.steps.length);
  }

  function moveStep(i, delta, total) { return clampStep(i + delta, total); }

  // What one side shows at shared position i: its step, or "done" once it has run out.
  function sideAt(trace, i) {
    if (i < trace.steps.length) { return { kind: 'step', step: trace.steps[i] }; }
    return { kind: 'done', outcome: trace.outcome };
  }

  function scoreCheck(check, optionIndex) {
    var options = check.options;
    var correctIndex = -1;
    options.forEach(function (o, k) { if (o.correct) { correctIndex = k; } });
    return { correct: optionIndex === correctIndex, correctIndex: correctIndex };
  }

  function has(o, k) { return Object.prototype.hasOwnProperty.call(o, k); }

  // Set of known ids from an array, or from an object's own keys. No prototype, so no inherited names.
  function idSet(known) {
    var set = Object.create(null);
    var list = Array.isArray(known) ? known : Object.keys(known || {});
    list.forEach(function (id) { set[id] = true; });
    return set;
  }

  // The id a location hash names, or null when it is malformed, empty or unknown.
  function parseHash(hash, knownIds) {
    var id;
    try { id = decodeURIComponent(String(hash || '').replace(/^#/, '')); } catch (e) { return null; }
    return idSet(knownIds)[id] === true ? id : null;
  }

  function emptyProgress() { return { units: Object.create(null), lastUnit: null }; }

  function freshUnit() { return { stepped: 0, checks: {}, firstChecks: {}, pitchRating: [], pitchText: '' }; }

  function unitOf(p, id) {
    if (!p.units[id]) { p.units[id] = freshUnit(); }
    return p.units[id];
  }

  function recordStep(p, id, step) {
    var u = unitOf(p, id);
    u.stepped = Math.max(u.stepped, step + 1);
    return p;
  }

  // checks holds the latest answer per question; firstChecks keeps the first and is never overwritten.
  function recordCheck(p, id, checkIndex, optionIndex) {
    var u = unitOf(p, id);
    u.checks[checkIndex] = optionIndex;
    if (!has(u.firstChecks, checkIndex)) { u.firstChecks[checkIndex] = optionIndex; }
    return p;
  }

  function recordPitch(p, id, text, rating) {
    var u = unitOf(p, id);
    u.pitchText = String(text);
    u.pitchRating = rating.slice();
    return p;
  }

  // "right" or "wrong" for the first option chosen on a question, null while unanswered.
  function firstTry(p, id, checkIndex, check) {
    var u = p.units[id];
    if (!u || !has(u.firstChecks, checkIndex)) { return null; }
    return scoreCheck(check, u.firstChecks[checkIndex]).correct ? 'right' : 'wrong';
  }

  function setLastUnit(p, id) { p.lastUnit = id; return p; }

  // meta: {id, steps, checks}. A unit is done when every step was seen and every check answered.
  function unitDone(p, meta) {
    var u = p.units[meta.id];
    if (!u) { return false; }
    for (var i = 0; i < meta.checks; i++) {
      if (!has(u.checks, i)) { return false; }
    }
    return u.stepped >= meta.steps;
  }

  function pathDone(path, metaById, p) {
    var total = path.units.length;
    var done = path.units.filter(function (id) { return metaById[id] && unitDone(p, metaById[id]); }).length;
    return { done: done, total: total, complete: total > 0 && done === total };
  }

  // Advisory only: the page names what to start with but never blocks.
  function pathUnlock(path, paths, metaById, p) {
    var byId = {};
    paths.forEach(function (d) { byId[d.id] = d; });
    var missing = path.requires.filter(function (rid) {
      var dep = byId[rid];
      if (!dep) { return false; }
      return dep.units.length > 0 ? !pathDone(dep, metaById, p).complete : false;
    }).map(function (rid) { return byId[rid].title; });
    return { unlocked: missing.length === 0, start: missing };
  }

  function validProgress(v) {
    return v && typeof v === 'object' && v.units && typeof v.units === 'object';
  }

  function numberMap(v) {
    var out = {};
    if (!v || typeof v !== 'object' || Array.isArray(v)) { return out; }
    Object.keys(v).forEach(function (k) { if (typeof v[k] === 'number' && isFinite(v[k])) { out[k] = v[k]; } });
    return out;
  }

  function normaliseUnit(e) {
    var u = freshUnit();
    if (!e || typeof e !== 'object') { return u; }
    if (typeof e.stepped === 'number' && isFinite(e.stepped) && e.stepped > 0) { u.stepped = Math.floor(e.stepped); }
    u.checks = numberMap(e.checks);
    u.firstChecks = numberMap(e.firstChecks);
    if (Array.isArray(e.pitchRating)) { u.pitchRating = e.pitchRating.map(Boolean); }
    if (typeof e.pitchText === 'string') { u.pitchText = e.pitchText; }
    return u;
  }

  // Stored progress is untrusted: rebuild every entry in the expected shape and drop unknown ids.
  function normaliseProgress(v, knownIds) {
    var out = emptyProgress();
    var known = knownIds === undefined ? null : idSet(knownIds);
    Object.keys(v.units).forEach(function (id) {
      if (known && known[id] !== true) { return; }
      out.units[id] = normaliseUnit(v.units[id]);
    });
    if (typeof v.lastUnit === 'string' && (!known || known[v.lastUnit] === true)) { out.lastUnit = v.lastUnit; }
    return out;
  }

  // The mark to highlight on each side at the shared step position.
  function marksFor(traces, step) {
    function at(t) {
      var s = t && t.steps[step];
      return s && s.mark ? s.mark : '';
    }
    return { without: at(traces && traces.without), with: at(traces && traces.with) };
  }

  // Splits a flow line into segments; only a whole bracketed token equal to a side's mark is marked.
  function splitLine(line, marks) {
    var out = [];
    var last = 0;
    var re = /\[[^\]]*\]/g;
    var m;
    function push(text, side) { if (text) { out.push({ text: text, side: side }); } }
    while ((m = re.exec(line)) !== null) {
      var w = marks.without !== '' && m[0] === marks.without;
      var x = marks.with !== '' && m[0] === marks.with;
      if (!w && !x) { continue; }
      push(line.slice(last, m.index), '');
      push(m[0], w && x ? 'both' : (w ? 'without' : 'with'));
      last = m.index + m[0].length;
    }
    push(line.slice(last), '');
    return out.length ? out : [{ text: '', side: '' }];
  }

  // Storage may be absent, blocked or full. Every access is guarded; on failure keep memory only.
  function createStore(getStorage, knownIds) {
    var state = emptyProgress();
    var failed = false;
    var told = false;

    function fail() { failed = true; }

    function load() {
      try {
        var raw = getStorage().getItem(KEY);
        if (raw) {
          var parsed = JSON.parse(raw);
          if (validProgress(parsed)) { state = normaliseProgress(parsed, knownIds); }
        }
      } catch (e) { fail(); }
      return state;
    }

    function save() {
      try { getStorage().setItem(KEY, JSON.stringify(state)); } catch (e) { fail(); }
    }

    function reset() {
      state = emptyProgress();
      try { getStorage().removeItem(KEY); } catch (e) { fail(); }
      return state;
    }

    // True exactly once after a failure, so the page shows "progress not saved" once.
    function takeNotice() {
      if (failed && !told) { told = true; return true; }
      return false;
    }

    return {
      load: load, save: save, reset: reset, takeNotice: takeNotice,
      get: function () { return state; },
      saved: function () { return !failed; }
    };
  }

  var CEILING_NOTE = '(both arms passed every run; the probes had no case where the pattern could help)';
  var VERDICT_LABELS = {
    'win/cost': 'win: same decisions, lower cost',
    'loss/passes': 'loss: worse decisions',
    'loss/cost': 'loss: no gain, higher cost'
  };

  // The verdict with why it is what it is, from verdict, decided_by and ceiling of a measured result.
  function verdictLabel(r) {
    var label = VERDICT_LABELS[r.verdict + '/' + r.decided_by] || r.verdict;
    return r.ceiling ? label + ' ' + CEILING_NOTE : label;
  }

  var api = {
    verdictLabel: verdictLabel,
    KEY: KEY, clampStep: clampStep, syncTotal: syncTotal, moveStep: moveStep, sideAt: sideAt,
    scoreCheck: scoreCheck, emptyProgress: emptyProgress, recordStep: recordStep,
    recordCheck: recordCheck, recordPitch: recordPitch, setLastUnit: setLastUnit,
    unitDone: unitDone, parseHash: parseHash, firstTry: firstTry, marksFor: marksFor, splitLine: splitLine, pathDone: pathDone, pathUnlock: pathUnlock, createStore: createStore
  };

  if (typeof module !== 'undefined' && module.exports) { module.exports = api; } else { root.LearnLogic = api; }
}(this));
