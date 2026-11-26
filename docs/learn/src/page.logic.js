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

  function emptyProgress() { return { units: {}, lastUnit: null }; }

  function unitOf(p, id) {
    if (!p.units[id]) { p.units[id] = { stepped: 0, checks: {}, pitchRating: [], pitchText: '' }; }
    return p.units[id];
  }

  function recordStep(p, id, step) {
    var u = unitOf(p, id);
    u.stepped = Math.max(u.stepped, step + 1);
    return p;
  }

  function recordCheck(p, id, checkIndex, optionIndex) {
    unitOf(p, id).checks[checkIndex] = optionIndex;
    return p;
  }

  function recordPitch(p, id, text, rating) {
    var u = unitOf(p, id);
    u.pitchText = String(text);
    u.pitchRating = rating.slice();
    return p;
  }

  function setLastUnit(p, id) { p.lastUnit = id; return p; }

  // meta: {id, steps, checks}. A unit is done when every step was seen and every check answered.
  function unitDone(p, meta) {
    var u = p.units[meta.id];
    if (!u) { return false; }
    var answered = Object.keys(u.checks).length;
    return u.stepped >= meta.steps && answered >= meta.checks;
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

  // Storage may be absent, blocked or full. Every access is guarded; on failure keep memory only.
  function createStore(getStorage) {
    var state = emptyProgress();
    var failed = false;
    var told = false;

    function fail() { failed = true; }

    function load() {
      try {
        var raw = getStorage().getItem(KEY);
        if (raw) {
          var parsed = JSON.parse(raw);
          if (validProgress(parsed)) { state = parsed; if (state.lastUnit === undefined) { state.lastUnit = null; } }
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

  var api = {
    KEY: KEY, clampStep: clampStep, syncTotal: syncTotal, moveStep: moveStep, sideAt: sideAt,
    scoreCheck: scoreCheck, emptyProgress: emptyProgress, recordStep: recordStep,
    recordCheck: recordCheck, recordPitch: recordPitch, setLastUnit: setLastUnit,
    unitDone: unitDone, pathDone: pathDone, pathUnlock: pathUnlock, createStore: createStore
  };

  if (typeof module !== 'undefined' && module.exports) { module.exports = api; } else { root.LearnLogic = api; }
}(this));
