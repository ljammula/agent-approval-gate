// DOM wiring for the learning page. All decisions live in page.logic.js.
(function () {
  'use strict';
  var L = window.LearnLogic;
  var data = JSON.parse(document.getElementById('learn-data').textContent);
  var units = Object.create(null);
  var meta = Object.create(null);
  var progressIds = ['choosing'];
  data.units.forEach(function (u) {
    units[u.id] = u;
    meta[u.id] = { id: u.id, steps: u.traces ? L.syncTotal(u.traces) : 0, checks: u.checks.length };
    progressIds.push(u.id);
  });
  data.paths.forEach(function (p) {
    (p.scenarios || []).forEach(function (s) { progressIds.push('choosing:' + s.id); });
  });
  var store = L.createStore(function () { return window.localStorage; }, progressIds);
  var progress = store.load();
  var $main = document.getElementById('main');
  var $nav = document.getElementById('nav');
  var $notice = document.getElementById('notice');
  var view = { id: null, step: 0, total: 0, redraw: null };

  function h(tag, attrs) {
    var node = document.createElement(tag);
    Object.keys(attrs || {}).forEach(function (k) {
      if (k === 'class') { node.className = attrs[k]; } else if (k.indexOf('on') === 0) { node.addEventListener(k.slice(2), attrs[k]); } else { node.setAttribute(k, attrs[k]); }
    });
    addChildren(node, Array.prototype.slice.call(arguments, 2));
    return node;
  }

  function addChildren(node, list) {
    list.forEach(function (c) {
      if (c === null || c === undefined) { return; }
      if (Array.isArray(c)) { addChildren(node, c); return; }
      node.appendChild(typeof c === 'string' ? document.createTextNode(c) : c);
    });
  }

  function persist() {
    store.save();
    if (store.takeNotice()) { $notice.hidden = false; }
  }

  function badge(state) { return h('span', { 'class': 'badge ' + state }, state); }

  function pathOf(id) { return data.paths.filter(function (p) { return p.id === id; })[0]; }

  // ---- navigation ----

  function navLink(u) {
    var done = L.unitDone(progress, meta[u.id]);
    var a = h('a', { href: '#' + u.id, 'class': done ? 'done' : '' }, h('span', {}, u.title), u.out_of_scope ? h('span', { 'class': 'badge scope' }, 'out of scope') : badge(u.state));
    if (view.id === u.id) { a.setAttribute('aria-current', 'page'); }
    return a;
  }

  function navPath(p) {
    var st = L.pathDone(p, meta, progress);
    var lock = L.pathUnlock(p, data.paths, meta, progress);
    var head = h('h2', {}, h('span', {}, p.title), h('span', { 'class': 'count' }, p.units.length ? st.done + ' of ' + st.total + ' done' : ''));
    var box = h('div', { 'class': 'path' }, head);
    if (!lock.unlocked) { box.appendChild(h('p', { 'class': 'advice' }, 'Start with ' + lock.start.join(', '))); }
    var list = h('ul');
    p.units.forEach(function (id) { list.appendChild(h('li', {}, navLink(units[id]))); });
    if (p.scenarios) {
      var a = h('a', { href: '#choosing' }, h('span', {}, p.scenarios.length + ' situations'));
      if (view.id === 'choosing') { a.setAttribute('aria-current', 'page'); }
      list.appendChild(h('li', {}, a));
    }
    box.appendChild(list);
    return box;
  }

  function renderNav() {
    $nav.textContent = '';
    data.paths.forEach(function (p) { $nav.appendChild(navPath(p)); });
  }

  // ---- unit view ----

  function renderFlow(u) {
    var pre = h('pre', { 'class': 'flow', 'aria-label': 'Flow of ' + u.title });
    function draw() {
      pre.textContent = '';
      var marks = L.marksFor(u.traces, view.step);
      u.flow.forEach(function (line, i) {
        if (i > 0) { pre.appendChild(document.createTextNode('\n')); }
        appendLine(pre, line, marks);
      });
    }
    draw();
    return { node: pre, draw: draw };
  }

  function appendLine(pre, line, marks) {
    L.splitLine(line, marks).forEach(function (seg) {
      pre.appendChild(seg.side ? h('mark', { 'class': seg.side }, seg.text) : document.createTextNode(seg.text));
    });
  }

  function traceSource(t) {
    var names = { illustrative: 'Illustrative: hand-written, not a run', scripted: 'Scripted run', recorded: 'Recorded run (Go test)' };
    return names[t.source] || 'Live run';
  }

  function lane(kind, label, trace) {
    var side = L.sideAt(trace, view.step);
    var box = h('div', { 'class': 'lane ' + kind }, h('h4', {}, h('span', {}, label), h('span', { 'class': 'src' }, traceSource(trace))));
    if (side.kind === 'done') {
      box.appendChild(h('p', { 'class': 'pending' }, 'No further step on this side.'));
      return box;
    }
    var s = side.step;
    box.appendChild(h('div', {}, h('span', { 'class': 'actor' }, s.actor), h('span', { 'class': 'step-name' }, s.name)));
    box.appendChild(h('dl', { 'class': 'io' }, h('dt', {}, 'Input'), h('dd', {}, s.input), h('dt', {}, 'Output'), h('dd', {}, s.output)));
    box.appendChild(h('p', { 'class': 'note' }, s.note));
    return box;
  }

  function renderSteps(u) {
    var wrap = h('div');
    var lanes = h('div', { 'class': 'lanes', 'aria-live': 'polite' });
    var pos = h('span', { 'class': 'pos' });
    var back = h('button', { 'class': 'plain', type: 'button', onclick: function () { go(-1); } }, 'Back');
    var next = h('button', { 'class': 'plain', type: 'button', onclick: function () { go(1); } }, 'Next');
    var flow = renderFlow(u);
    function draw() {
      lanes.textContent = '';
      lanes.appendChild(lane('without', 'Without', u.traces.without));
      lanes.appendChild(lane('with', 'With', u.traces.with));
      pos.textContent = 'Step ' + (view.step + 1) + ' of ' + view.total;
      back.disabled = view.step === 0;
      next.disabled = view.step === view.total - 1;
      flow.draw();
    }
    function go(d) {
      view.step = L.moveStep(view.step, d, view.total);
      L.recordStep(progress, u.id, view.step);
      persist();
      draw();
      renderNav();
    }
    view.redraw = go;
    L.recordStep(progress, u.id, view.step);
    draw();
    wrap.appendChild(h('section', {}, h('h3', {}, 'Flow'), flow.node));
    wrap.appendChild(h('section', {}, h('h3', {}, 'Without and with, step by step'),
      h('div', { 'class': 'stepper' }, back, next, pos, h('span', { 'class': 'hint' }, 'Arrow keys also step')), lanes,
      h('div', { 'class': 'outcomes' }, h('p', { 'class': 'without' }, h('strong', {}, 'Without: '), u.traces.without.outcome), h('p', { 'class': 'with' }, h('strong', {}, 'With: '), u.traces.with.outcome))));
    return wrap;
  }

  function renderNoTraces(u) {
    return h('section', {}, h('h3', {}, 'Flow'), renderFlow(u).node, h('p', { 'class': 'pending' }, 'The without and with walk-through for this pattern is not written yet.'));
  }

  function renderCosts(u) {
    var cw = u.confused_with.map(function (c) {
      return h('li', {}, h('a', { href: '#' + c.id }, units[c.id].title), ': ' + c.difference);
    });
    return h('section', {}, h('div', { 'class': 'two' }, h('div', {}, h('h3', {}, 'Cost'), h('p', {}, u.cost)), h('div', {}, h('h3', {}, 'Not for'), h('p', {}, u.not_for))),
      cw.length ? h('div', { style: 'margin-top:16px' }, h('h3', {}, 'Often confused with'), h('ul', { 'class': 'plain' }, cw)) : null);
  }

  function renderCheck(u, ci) {
    var check = u.checks[ci];
    var box = h('div', { 'class': 'check' });
    function draw() {
      box.textContent = '';
      var chosen = progress.units[u.id] && progress.units[u.id].checks[ci];
      var answered = chosen !== undefined;
      box.className = 'check' + (answered ? ' revealed' : '');
      box.appendChild(h('p', { 'class': 'q' }, check.question));
      var first = L.firstTry(progress, u.id, ci, check);
      if (first) { box.appendChild(h('p', { 'class': 'first-try ' + first }, 'First try: ' + first)); }
      check.options.forEach(function (o, oi) { box.appendChild(optionNode(u, ci, o, oi, chosen, answered, draw)); });
    }
    draw();
    return box;
  }

  function optionNode(u, ci, o, oi, chosen, answered, redraw) {
    var btn = h('button', { 'class': 'opt', type: 'button', 'aria-pressed': String(chosen === oi), onclick: function () {
      L.recordCheck(progress, u.id, ci, oi);
      persist();
      redraw();
      renderNav();
    } }, o.text);
    var node = h('div', {}, btn);
    if (answered) {
      node.appendChild(h('p', { 'class': 'why' }, h('span', { 'class': 'verdict ' + (o.correct ? 'good' : 'bad') }, o.correct ? 'Correct.' : 'Not this one.'), o.why));
    }
    return node;
  }

  function renderPitch(u) {
    var p = u.pitch;
    var saved = progress.units[u.id] || { pitchText: '', pitchRating: [] };
    var text = h('textarea', { id: 'pitch-text', 'aria-label': 'Your answer' });
    text.value = saved.pitchText;
    var boxes = p.rubric.map(function (r, i) {
      var cb = h('input', { type: 'checkbox' });
      cb.checked = !!saved.pitchRating[i];
      return { cb: cb, label: h('li', {}, h('label', {}, cb, h('span', {}, r))) };
    });
    function save() {
      L.recordPitch(progress, u.id, text.value, boxes.map(function (b) { return b.cb.checked; }));
      persist();
    }
    text.addEventListener('input', save);
    boxes.forEach(function (b) { b.cb.addEventListener('change', save); });
    return h('section', {}, h('h3', {}, 'Explain it to a customer'), h('p', {}, p.prompt), text,
      h('p', { 'class': 'pending' }, 'Then rate yourself: tick what your answer did.'), h('ul', { 'class': 'rubric' }, boxes.map(function (b) { return b.label; })));
  }

  function srcText(s) {
    var out = [];
    if (s.gulli !== null) { out.push('Gulli, Agentic Design Patterns, chapter ' + s.gulli); }
    if (s.anthropic !== null) { out.push('Anthropic, Building effective agents: ' + s.anthropic); }
    return out.length ? out.join('; ') : 'none';
  }

  function fileLink(file, live, phase) {
    return live ? h('a', { href: '../../' + file }, file) : h('span', { 'class': 'pending' }, file + ' (phase ' + phase + ')');
  }

  var VERDICTS = { win: 'A win: better than the baseline.', loss: 'A loss: worse decisions than the baseline, or the same decisions at a higher cost.', tie: 'A tie: no clear difference from the baseline.' };

  function usd(c) { return c === null ? 'n/a' : '$' + c.toFixed(4); }

  function renderResult(u) {
    if (!u.result) { return null; }
    var r = u.result;
    var text = r.metric + ' over ' + r.n + ' runs of ' + r.cases.length + ' cases: with ' + r.with + ', without ' + r.without + '. ' + VERDICTS[r.verdict] + ' (' + L.verdictLabel(r) + ').' +
      ' Cost per task: with ' + usd(r.cost_with) + ', without ' + usd(r.cost_without) + '. ';
    return h('div', { 'class': 'measured-box' + (u.loss ? ' loss' : '') }, text,
      h('a', { href: '../../' + r.sources.with }, 'with'), ' ', h('a', { href: '../../' + r.sources.without }, 'without'));
  }

  function renderLinks(u) {
    var walk = u.state === 'concept' ? h('span', { 'class': 'pending' }, h('code', { 'class': 'cmd' }, u.eval.walk), ' (phase ' + u.code.phase + ')') : h('code', { 'class': 'cmd' }, u.eval.walk);
    return h('section', {}, h('h3', {}, 'In this repo'),
      h('p', {}, 'Scenario (' + u.scenario.example + '): ' + u.scenario.text + '. Spec switch: ', h('code', { 'class': 'cmd' }, u.switch)),
      h('div', { 'class': 'links' }, h('span', {}, 'Code: ', fileLink(u.code.file, u.code_live, u.code.phase)),
        h('span', {}, 'Eval: ', fileLink(u.eval.file, u.eval_live, u.code.phase)), h('span', {}, 'Walk: ', walk)), renderResult(u));
  }

  function renderUnit(u) {
    view.id = u.id; view.step = 0; view.total = u.traces ? L.syncTotal(u.traces) : 0; view.redraw = null;
    var root = h('article', {}, h('h2', { 'class': 'unit-title' }, u.title),
      h('p', { 'class': 'meta' }, badge(u.state), h('span', {}, pathOf(u.path).title + ' path'), u.aliases.length ? h('span', {}, 'also called: ' + u.aliases.join('; ')) : null));
    if (u.out_of_scope) {
      root.appendChild(h('section', {}, h('p', { 'class': 'problem' }, 'Out of scope here. ' + u.out_of_scope), h('p', { 'class': 'pending' }, 'Sources: ' + srcText(u.sources))));
      return root;
    }
    root.appendChild(h('section', {}, h('h3', {}, 'Problem'), h('p', { 'class': 'problem' }, u.problem)));
    root.appendChild(u.traces ? renderSteps(u) : renderNoTraces(u));
    root.appendChild(renderCosts(u));
    var checks = h('section', {}, h('h3', {}, 'Check yourself'));
    u.checks.forEach(function (c, i) { checks.appendChild(renderCheck(u, i)); });
    root.appendChild(checks);
    if (u.pitch) { root.appendChild(renderPitch(u)); }
    root.appendChild(renderLinks(u));
    root.appendChild(h('section', {}, h('h3', {}, 'Sources'), h('p', {}, srcText(u.sources))));
    return root;
  }

  // ---- choosing and home ----

  function renderChoosing() {
    view.id = 'choosing'; view.redraw = null;
    var p = pathOf('choosing');
    var root = h('article', {}, h('h2', { 'class': 'unit-title' }, p.title), h('p', { 'class': 'meta' }, p.summary));
    p.scenarios.forEach(function (s, si) { root.appendChild(choosingCard(s, si)); });
    return root;
  }

  function choosingCard(s, si) {
    var box = h('div', { 'class': 'sc' });
    var key = 'choosing:' + s.id;
    function draw() {
      box.textContent = '';
      var chosen = progress.units[key] && progress.units[key].checks[0];
      var answered = chosen !== undefined;
      box.className = 'sc check' + (answered ? ' revealed' : '');
      box.appendChild(h('p', { 'class': 'q' }, 'Situation ' + (si + 1) + '. ' + s.text));
      s.options.forEach(function (o, oi) {
        var btn = h('button', { 'class': 'opt', type: 'button', 'aria-pressed': String(chosen === oi), onclick: function () {
          L.recordCheck(progress, key, 0, oi); persist(); draw();
        } }, o.text);
        var node = h('div', {}, btn);
        if (answered) { node.appendChild(h('p', { 'class': 'why' }, h('span', { 'class': 'verdict ' + (o.correct ? 'good' : 'bad') }, o.correct ? 'Correct.' : 'Not this one.'), o.why)); }
        box.appendChild(node);
      });
    }
    draw();
    return box;
  }

  function renderHome() {
    view.id = null; view.redraw = null;
    var first = data.units[0];
    var last = progress.lastUnit && units[progress.lastUnit];
    var go = last || first;
    return h('article', { 'class': 'intro' }, h('h2', { 'class': 'unit-title' }, 'Learn the patterns by what goes wrong without them'),
      h('p', { 'class': 'problem' }, 'Each lesson starts from a failure in a refund or delivery task, then walks the same task with and without the pattern.'),
      h('p', {}, 'Grey badges are concepts: the code is planned, and every walk-through is hand-written. Blue means the code and its eval exist in this repo. Green means a committed run measured it.'),
      h('p', {}, h('a', { href: '#' + go.id }, last ? 'Continue with ' + go.title : 'Start with ' + go.title)),
      h('p', {}, 'Building an agent in another repository? ', h('a', { href: '../build-an-agent.md' }, 'Read the build an agent guide.')));
  }

  // ---- routing ----

  function show() {
    var id = L.parseHash(location.hash, ['choosing'].concat(Object.keys(units)));
    var node;
    if (id === 'choosing') { node = renderChoosing(); } else if (id) { node = renderUnit(units[id]); L.setLastUnit(progress, id); persist(); } else { node = renderHome(); }
    $main.textContent = '';
    $main.appendChild(node);
    renderNav();
    document.title = (view.id && units[view.id] ? units[view.id].title + ': ' : '') + 'Agentic design patterns';
    $nav.classList.remove('open');
    document.getElementById('nav-toggle').setAttribute('aria-expanded', 'false');
    window.scrollTo(0, 0);
  }

  function onKey(e) {
    var t = e.target && e.target.tagName;
    if (!view.redraw || t === 'TEXTAREA' || t === 'INPUT' || e.altKey || e.ctrlKey || e.metaKey) { return; }
    if (e.key === 'ArrowRight') { view.redraw(1); e.preventDefault(); } else if (e.key === 'ArrowLeft') { view.redraw(-1); e.preventDefault(); }
  }

  document.getElementById('reset').addEventListener('click', function () {
    if (!window.confirm('Clear all saved progress on this device?')) { return; }
    progress = store.reset();
    persist();
    show();
  });
  document.getElementById('nav-toggle').addEventListener('click', function () {
    var open = $nav.classList.toggle('open');
    this.setAttribute('aria-expanded', String(open));
  });
  window.addEventListener('hashchange', show);
  document.addEventListener('keydown', onKey);
  show();
}());
