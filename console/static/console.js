// The console page: DOM and fetch only. Every string from the server is untrusted, so text goes
// in through textContent; nothing here builds HTML or a link from it.
(function () {
  'use strict';
  var L = window.ConsoleLogic;
  // session counts sign-ins and sign-outs, so an answer to a request from an earlier session is dropped.
  var state = { token: '', me: null, timer: null, session: 0, refreshedAt: '' };

  function $(id) { return document.getElementById(id); }

  function el(tag, text, attrs) {
    var n = document.createElement(tag);
    if (text !== undefined && text !== null) { n.textContent = String(text); }
    Object.keys(attrs || {}).forEach(function (k) { n.setAttribute(k, attrs[k]); });
    return n;
  }

  function add(parent) {
    for (var i = 1; i < arguments.length; i++) { parent.appendChild(arguments[i]); }
    return parent;
  }

  function clear(node) { while (node.firstChild) { node.removeChild(node.firstChild); } }

  // api sends one request with the token; it has no timeout (an approval runs the action). A 401
  // signs out. It resolves {status, body, stale}; stale is true when the session changed while the
  // request was out, and the caller then ignores the answer. A network error rejects.
  function api(req) {
    var session = state.session;
    var init = { method: req.method, headers: { Authorization: 'Bearer ' + state.token } };
    if (req.body !== null) {
      init.body = JSON.stringify(req.body);
      init.headers['Content-Type'] = 'application/json';
    }
    return fetch(req.path, init).then(function (res) {
      return res.json().catch(function () { return null; }).then(function (body) {
        var stale = session !== state.session;
        if (res.status === 401 && !stale && state.token !== '') { signOut('token not accepted'); }
        return { status: res.status, body: body, stale: stale };
      });
    });
  }

  // ---- session ----

  function setSignedIn(me) {
    state.me = me;
    $('session').textContent = 'signed in as ' + me.id + ' (' + me.role + ')';
    $('signin').hidden = true;
    $('app').hidden = false;
    $('readonly').hidden = !L.readOnly(me.role);
    refresh();
    schedule();
  }

  function signOut(message) {
    state.session++;
    state.token = '';
    state.me = null;
    $('token').value = '';
    $('session').textContent = 'not signed in';
    $('signin-error').textContent = message || '';
    $('signin').hidden = false;
    $('app').hidden = true;
    ['pending', 'reports', 'recent', 'history'].forEach(function (id) { clear($(id)); });
    ['pending-cap', 'reports-cap', 'history-cap', 'load-error'].forEach(function (id) { $(id).textContent = ''; });
    $('refreshed').textContent = 'not refreshed yet';
    state.refreshedAt = '';
    if (state.timer) { clearInterval(state.timer); state.timer = null; }
  }

  function onSignIn(ev) {
    ev.preventDefault();
    var token = $('token').value.trim();
    // A header value must be Latin-1; anything else is a bad paste, not a network problem.
    if (!/^[\x21-\x7e]+$/.test(token)) { $('signin-error').textContent = 'the token has characters a token cannot have'; return; }
    state.session++;
    state.token = token;
    $('signin-error').textContent = '';
    api(L.meRequest()).then(function (r) {
      if (r.stale) { return; }
      if (r.status === 200 && L.principal(r.body)) { $('token').value = ''; setSignedIn(r.body); return; }
      if (r.status === 200) { signOut('the server did not say who this token is'); return; }
      if (r.status !== 401) { signOut(L.errorLabel(r.status, r.body)); }
    }).catch(function () { signOut('could not reach the server'); });
  }

  // ---- lists ----

  // loadInto replaces a list with the server's answer, unless the answer is from an earlier session
  // or the list holds an open confirm step (rebuilding it would drop the step and its note).
  function loadInto(req, targetId, render, arrange) {
    return api(req).then(function (r) {
      if (r.stale) { return; }
      if (r.status !== 200) { $('load-error').textContent = L.errorLabel(r.status, r.body); return; }
      var target = $(targetId);
      if (target.querySelector('.step')) { return; }
      clear(target);
      var list = arrange(r.body);
      $(targetId + '-cap').textContent = L.capNotice(list);
      if (list.length === 0) { add(target, emptyState(targetId)); }
      list.forEach(function (item) { add(target, render(item)); });
    });
  }

  function emptyState(listId) { return el('p', L.emptyText(listId), { class: 'empty', 'data-test': 'empty' }); }

  function refresh() {
    if (state.token === '') { return; }
    var session = state.session;
    $('load-error').textContent = '';
    var jobs = [loadInto(L.pendingRequest(), 'pending', proposalCard, L.oldestFirst),
      loadInto(L.reportsRequest(), 'reports', reportCard, L.oldestFirst)];
    if ($('history-box').open) { jobs.push(loadHistory()); }
    Promise.all(jobs).then(function () {
      if (session !== state.session) { return; }
      state.refreshedAt = L.clock(new Date());
      $('refreshed').textContent = 'last refreshed ' + state.refreshedAt;
    }).catch(function () {
      if (session === state.session) { $('load-error').textContent = 'could not reach the server'; }
    });
  }

  function loadHistory() {
    return loadInto(L.historyRequest($('history-status').value), 'history', historyCard, L.newestFirst);
  }

  function stepOpen() { return document.querySelector('.step') !== null; }

  function schedule() {
    if (state.timer) { clearInterval(state.timer); }
    state.timer = setInterval(function () {
      var open = stepOpen();
      if (L.shouldPoll({ signedIn: state.token !== '', confirmOpen: open, hidden: document.hidden })) { refresh(); return; }
      if (open && state.token !== '') {
        $('refreshed').textContent = 'updates paused while a confirm step is open (last refreshed ' + (state.refreshedAt || 'never') + ')';
      }
    }, L.POLL_MS);
  }

  // ---- cards ----

  function keyValues(pairs) {
    if (!pairs) { return el('p', 'none'); }
    var dl = el('dl', null, { class: 'kv' });
    pairs.forEach(function (p) { add(dl, el('dt', p[0]), el('dd', p[1], p[2] ? { title: p[2] } : null)); });
    return dl;
  }

  function subjectText(s) { return s.kind + ' ' + s.id; }

  function labelled(text) { return el('p', text, { class: 'label' }); }

  // longText clamps long text and adds a show more toggle.
  function longText(text) {
    var wrap = el('div');
    var p = el('p', text);
    add(wrap, p);
    if (String(text).length > 280) {
      p.className = 'clamp';
      var more = el('button', 'show more', { type: 'button', 'data-test': 'show-more', class: 'btn' });
      more.addEventListener('click', function () {
        var open = p.className === '';
        p.className = open ? 'clamp' : '';
        more.textContent = open ? 'show more' : 'show less';
      });
      add(wrap, more);
    }
    return wrap;
  }

  function evidenceList(evidence) {
    var items = L.items(evidence);
    if (!items) { return el('p', 'none'); }
    var ul = el('ul');
    items.forEach(function (t) { add(ul, el('li', t)); });
    return ul;
  }

  function agentBlock(iv) {
    return add(el('div', null, { class: 'agent-text', 'data-test': 'agent-text' }),
      labelled('written by the agent'), longText(iv.reason), labelled('evidence'), evidenceList(iv.evidence));
  }

  function proposalCard(iv) {
    var card = el('article', null, { class: 'card', 'data-test': 'proposal', 'data-id': iv.id });
    var now = Date.now();
    add(card, el('h3', iv.kind + ' on ' + subjectText(iv.subject)),
      keyValues([['proposed by', iv.proposed_by], ['created', L.ago(iv.created_at, now) || iv.created_at, iv.created_at],
        ['expiry', L.expiresIn(iv.expires_at, now) || iv.expires_at, iv.expires_at]]),
      labelled('re-checked before it runs'), keyValues(L.pairs(iv.expect)),
      labelled('what will run'), add(el('pre'), el('code', L.formatArgs(iv.args))),
      agentBlock(iv));
    var actions = el('div', null, { class: 'actions' });
    add(card, actions, el('p', '', { class: 'result', 'data-test': 'result' }));
    if (L.claimed(iv)) {
      showResult(card.querySelector('.result'), L.stateParts(iv));
    } else if (!L.readOnly(state.me.role)) {
      add(actions, actionButton('approve', 'Approve', function () { openDecision(card, iv, 'approve'); }, 'primary'),
        actionButton('reject', 'Reject', function () { openDecision(card, iv, 'reject'); }, 'danger'));
    }
    return card;
  }

  function reportCard(rep) {
    var card = el('article', null, { class: 'card', 'data-test': 'report', 'data-id': rep.id });
    add(card, el('h3', 'report on ' + subjectText(rep.subject)),
      keyValues([['from', rep.agent], ['created', L.ago(rep.created_at, Date.now()) || rep.created_at, rep.created_at]]),
      add(el('div', null, { class: 'agent-text' }), labelled('written by the agent'), el('p', rep.title),
        longText(rep.body), labelled('evidence'), evidenceList(rep.evidence)));
    var actions = el('div', null, { class: 'actions' });
    add(card, actions, el('p', '', { class: 'result', 'data-test': 'result' }));
    if (!L.readOnly(state.me.role)) {
      add(actions, actionButton('ack', 'Acknowledge', function () { openAck(card, rep); }, 'primary'));
    }
    return card;
  }

  function historyCard(iv) {
    var card = el('article', null, { class: 'card', 'data-test': 'history-item' });
    return add(card, add(el('h3', iv.kind + ' on ' + subjectText(iv.subject) + ' '), badge(iv.status)),
      keyValues([['outcome', iv.outcome || 'none'], ['decided by', iv.decided_by || 'none'], ['decision note', iv.decision_note || 'none']]),
      agentBlock(iv));
  }

  // badge is a status in words, coloured by its class.
  function badge(status) { return el('span', L.statusWord(status), { class: 'badge ' + L.badgeClass(status) }); }

  // showResult writes a status badge and the text beside it (the outcome of a refusal) into a node.
  function showResult(node, parts) {
    clear(node);
    add(node, badge(parts.status));
    if (parts.detail) { add(node, document.createTextNode(' '), el('span', parts.detail, { class: 'detail', 'data-test': 'detail' })); }
  }

  function actionButton(test, text, onClick, variant) {
    var b = el('button', text, { type: 'button', 'data-test': test, class: 'btn' + (variant ? ' btn-' + variant : '') });
    b.addEventListener('click', onClick);
    return b;
  }

  // ---- decide and acknowledge ----

  // openStep replaces the card's buttons with an inline confirm step.
  function openStep(card, summary, action, send) {
    var actions = card.querySelector('.actions');
    var step = el('div', null, { class: 'step', 'data-test': 'step' });
    var note = el('textarea', '', { 'data-test': 'note', rows: '2', placeholder: action === 'reject' ? 'note (required)' : 'note (optional)', 'aria-label': 'note' });
    var err = el('p', '', { class: 'error', 'data-test': 'step-error', role: 'alert' });
    var confirm = actionButton('confirm', 'Confirm', function () {
      var bad = L.noteError(action, note.value);
      if (bad) { err.textContent = bad; return; }
      err.textContent = '';
      send(note.value, [confirm, cancel, note]);
    }, action === 'reject' ? 'danger' : 'primary');
    var cancel = actionButton('cancel', 'Cancel', function () { actions.hidden = false; card.removeChild(step); });
    add(step, el('p', summary, { class: 'summary', 'data-test': 'summary' }), note, confirm, cancel, err);
    actions.hidden = true;
    add(card, step);
    note.focus();
  }

  function setBusy(nodes, busy) { nodes.forEach(function (n) { n.disabled = busy; }); }

  function openDecision(card, iv, action) {
    var summary = action + ' ' + iv.kind + ' on ' + subjectText(iv.subject) + ' with ' + L.formatArgs(iv.args).replace(/\s+/g, ' ');
    openStep(card, summary, action, function (note, controls) {
      setBusy(controls, true);
      api(L.decisionRequest(action, iv.id, note)).then(function (r) {
        if (r.stale) { return; }
        if (r.status === 200 && r.body) { finish(card, iv, L.resultParts(r.body.status, r.body.outcome)); return; }
        setBusy(controls, false);
        card.querySelector('[data-test="step-error"]').textContent = L.errorLabel(r.status, r.body);
      }).catch(function () { recheck(card, iv, controls); });
    });
  }

  // recheck reads the intervention again after a network error; it never repeats the POST.
  function recheck(card, iv, controls) {
    var stepError = card.querySelector('[data-test="step-error"]');
    api(L.getRequest(iv.id)).then(function (r) {
      if (r.stale) { return; }
      if (r.status === 200 && L.settled(r.body)) {
        var parts = L.stateParts(r.body);
        parts.detail = 'no answer to the request; the server says' + (parts.detail ? ': ' + parts.detail : '');
        finish(card, iv, parts);
        return;
      }
      setBusy(controls, false);
      stepError.textContent = r.status === 200 ? 'the request did not arrive; the proposal is still pending, so you can try again'
        : 'could not reach the server; check the proposal before trying again';
    }).catch(function () {
      setBusy(controls, false);
      stepError.textContent = 'could not reach the server; check the proposal before trying again';
    });
  }

  function openAck(card, rep) {
    openStep(card, 'acknowledge the report on ' + subjectText(rep.subject), 'ack', function (note, controls) {
      setBusy(controls, true);
      api(L.ackRequest(rep.id, note)).then(function (r) {
        if (r.stale) { return; }
        if (r.status === 200 && r.body) { finish(card, rep, { status: 'acknowledged', detail: 'by ' + r.body.acked_by }); return; }
        setBusy(controls, false);
        card.querySelector('[data-test="step-error"]').textContent = L.errorLabel(r.status, r.body);
      }).catch(function () {
        setBusy(controls, false);
        card.querySelector('[data-test="step-error"]').textContent = 'could not reach the server; refresh before trying again';
      });
    });
  }

  // finish closes the step, shows the result on the card and records it in the session list. A decided
  // proposal leaves the pending list; the session list keeps its result.
  function finish(card, item, parts) {
    var step = card.querySelector('.step');
    if (step) { card.removeChild(step); }
    showResult(card.querySelector('.result'), parts);
    var li = el('li', (item.kind || 'report') + ' on ' + subjectText(item.subject) + ': ', { 'data-test': 'recent-item', 'data-id': item.id });
    var result = el('span', null, { class: 'result-inline' });
    showResult(result, parts);
    add($('recent'), add(li, result));
    var pending = $('pending');
    if (card.parentNode === pending) {
      pending.removeChild(card);
      if (pending.children.length === 0) { add(pending, emptyState('pending')); }
    }
  }

  // ---- start ----

  function init() {
    L.STATUSES.forEach(function (s) { add($('history-status'), el('option', L.statusWord(s), { value: s })); });
    $('history-status').value = L.DEFAULT_HISTORY;
    $('signin').addEventListener('submit', onSignIn);
    $('signout').addEventListener('click', function () { signOut(''); });
    $('refresh').addEventListener('click', refresh);
    $('history-box').addEventListener('toggle', function () { if ($('history-box').open) { loadHistory(); } });
    $('history-status').addEventListener('change', loadHistory);
  }

  init();
}());
