// Pure logic for the console: requests, labels, note rules, null-safe formatting, sorting, polling.
// No DOM. Works in a browser (global ConsoleLogic) and under node (module.exports).
(function (root) {
  'use strict';

  // The statuses the interventions API accepts (core/api/httpapi/interventions.go).
  var STATUSES = ['pending_approval', 'executed', 'refused', 'rejected', 'expired', 'denied', 'failed'];
  var POLL_MS = 10000;

  function meRequest() { return { method: 'GET', path: '/v1/me', body: null }; }

  function listRequest(kind, filter) {
    if (kind === 'reports') {
      return { method: 'GET', path: '/v1/reports?acked=' + (filter === 'acked' ? 'true' : 'false'), body: null };
    }
    return { method: 'GET', path: '/v1/interventions?status=' + encodeURIComponent(filter), body: null };
  }

  function pendingRequest() { return listRequest('interventions', 'pending_approval'); }
  function reportsRequest() { return listRequest('reports', 'unacked'); }
  function historyRequest(status) { return listRequest('interventions', status); }
  function getRequest(id) { return { method: 'GET', path: '/v1/interventions/' + encodeURIComponent(id), body: null }; }

  // action is "approve" or "reject"; the body is exactly {"note": ...}.
  function decisionRequest(action, id, note) {
    return { method: 'POST', path: '/v1/interventions/' + encodeURIComponent(id) + '/' + action, body: { note: String(note == null ? '' : note) } };
  }

  function ackRequest(id, note) {
    return { method: 'POST', path: '/v1/reports/' + encodeURIComponent(id) + '/ack', body: { note: String(note == null ? '' : note) } };
  }

  // The reason a note is not acceptable for the action, or '' when it is. Only reject needs one.
  function noteError(action, note) {
    if (action === 'reject' && String(note == null ? '' : note).trim() === '') {
      return 'a note is required to reject';
    }
    return '';
  }

  // The answer to an approve or reject is 200 even when the action did not succeed.
  function resultLabel(status, outcome) {
    if (status === 'executed') { return 'executed'; }
    if (status === 'refused') { return 'refused: ' + (outcome || ''); }
    if (status === 'failed') { return 'failed: ' + (outcome || ''); }
    return String(status);
  }

  function errorLabel(httpStatus, body) {
    if (body && typeof body.error === 'string' && body.error !== '') { return body.error; }
    return 'request failed (' + httpStatus + ')';
  }

  // [[key, value], ...] sorted by key, or null for JSON null or a non-object.
  function pairs(v) {
    if (v === null || typeof v !== 'object' || Array.isArray(v)) { return null; }
    return Object.keys(v).sort().map(function (k) { return [k, typeof v[k] === 'string' ? v[k] : JSON.stringify(v[k])]; });
  }

  function formatArgs(v) {
    if (v === null || v === undefined) { return 'none'; }
    return JSON.stringify(v, null, 2);
  }

  // A list of strings, or null for JSON null or an empty list.
  function items(v) {
    if (!Array.isArray(v) || v.length === 0) { return null; }
    return v.map(function (x) { return typeof x === 'string' ? x : JSON.stringify(x); });
  }

  function byCreatedAt(a, b) {
    var x = Date.parse(a.created_at), y = Date.parse(b.created_at);
    return (isNaN(x) ? 0 : x) - (isNaN(y) ? 0 : y);
  }

  // Oldest first; the input is not changed.
  function oldestFirst(list) { return (Array.isArray(list) ? list.slice() : []).sort(byCreatedAt); }

  function readOnly(role) { return role !== 'person'; }

  function shouldPoll(s) { return !!s.signedIn && !s.confirmOpen && !s.hidden; }

  function clock(d) {
    function two(n) { return (n < 10 ? '0' : '') + n; }
    return two(d.getHours()) + ':' + two(d.getMinutes()) + ':' + two(d.getSeconds());
  }

  var api = {
    STATUSES: STATUSES, POLL_MS: POLL_MS, meRequest: meRequest, pendingRequest: pendingRequest,
    reportsRequest: reportsRequest, historyRequest: historyRequest, getRequest: getRequest,
    decisionRequest: decisionRequest, ackRequest: ackRequest, noteError: noteError,
    resultLabel: resultLabel, errorLabel: errorLabel, pairs: pairs, formatArgs: formatArgs,
    items: items, oldestFirst: oldestFirst, readOnly: readOnly, shouldPoll: shouldPoll, clock: clock
  };

  if (typeof module !== 'undefined' && module.exports) { module.exports = api; } else { root.ConsoleLogic = api; }
}(this));
