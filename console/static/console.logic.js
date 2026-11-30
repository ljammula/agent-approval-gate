// Pure logic for the console: requests, labels, note rules, null-safe formatting, sorting, polling.
// No DOM. Works in a browser (global ConsoleLogic) and under node (module.exports).
(function (root) {
  'use strict';

  // The statuses the interventions API accepts (core/api/httpapi/interventions.go).
  var STATUSES = ['pending_approval', 'executed', 'refused', 'rejected', 'expired', 'denied', 'failed'];
  var POLL_MS = 10000;
  // The history list opens on this status.
  var DEFAULT_HISTORY = 'executed';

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

  // The status as a badge shows it, and the text that goes with it: a refusal or a failure carries
  // the outcome, which says why. The label above is the same pair as one string.
  function resultParts(status, outcome) {
    var detail = (status === 'refused' || status === 'failed') ? String(outcome || '') : '';
    return { status: String(status), detail: detail };
  }

  // The status enum as words: "pending_approval" reads "pending approval".
  function statusWord(status) { return String(status).replace(/_/g, ' '); }

  // The badge class of a status: green for what ran, red for what was refused or failed, amber for
  // what waits, grey for the rest.
  function badgeClass(status) {
    if (status === 'executed' || status === 'acknowledged') { return 'badge-good'; }
    if (status === 'refused' || status === 'failed') { return 'badge-bad'; }
    if (status === 'pending_approval') { return 'badge-warn'; }
    return 'badge-muted';
  }

  function plural(n, unit) { return n + ' ' + unit + (n === 1 ? '' : 's'); }

  // A span of milliseconds as "5 min", "3 hours" or "2 days", rounded down.
  function span(ms) {
    var min = Math.floor(ms / 60000);
    if (min < 60) { return min + ' min'; }
    var hours = Math.floor(min / 60);
    if (hours < 48) { return plural(hours, 'hour'); }
    return plural(Math.floor(hours / 24), 'day');
  }

  // "3 min ago" for a past time; '' when the time does not parse. now is a Date or milliseconds.
  function ago(iso, now) {
    var t = Date.parse(iso);
    if (isNaN(t) || isNaN(Number(now))) { return ''; }
    var ms = Number(now) - t;
    return ms < 60000 ? 'just now' : span(ms) + ' ago';
  }

  // "expires in 14 min" before the time, "expired" from it on; '' when the time does not parse.
  function expiresIn(iso, now) {
    var t = Date.parse(iso);
    if (isNaN(t) || isNaN(Number(now))) { return ''; }
    var ms = t - Number(now);
    return ms <= 0 ? 'expired' : 'expires in ' + (ms < 60000 ? 'under 1 min' : span(ms));
  }

  // What an empty list says, by the id of the element that holds it.
  function emptyText(listId) {
    if (listId === 'pending') { return 'No proposals waiting for a person.'; }
    if (listId === 'reports') { return 'No reports to acknowledge.'; }
    return 'Nothing with this status.';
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
    if (v === null || v === undefined) { return 'no arguments'; }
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

  // Newest first; the input is not changed.
  function newestFirst(list) { return oldestFirst(list).reverse(); }

  // The server answers a list with at most LIST_CAP items, the newest ones. A full answer may hide
  // older items, so the page says so.
  var LIST_CAP = 200;
  function capNotice(list) {
    if (!Array.isArray(list) || list.length < LIST_CAP) { return ''; }
    return 'showing the newest ' + LIST_CAP + '; older ones are not shown';
  }

  // A decision whose answer was lost is settled once the server has recorded a decider: the row
  // stays pending_approval with decided_by set while the action runs, then takes its final status.
  function settled(iv) {
    if (!iv || typeof iv.status !== 'string' || iv.status === '') { return false; }
    return iv.status !== 'pending_approval' || claimed(iv);
  }

  // A pending proposal someone already approved, whose action is still running.
  function claimed(iv) { return !!iv && iv.status === 'pending_approval' && typeof iv.decided_by === 'string' && iv.decided_by !== ''; }

  // The label for an intervention's state, including one still being carried out.
  function stateLabel(iv) {
    if (claimed(iv)) { return 'being carried out (decided by ' + iv.decided_by + ')'; }
    return resultLabel(iv.status, iv.outcome);
  }

  // The same state as a status and a detail, for a badge and the text beside it.
  function stateParts(iv) {
    if (claimed(iv)) { return { status: 'pending_approval', detail: 'being carried out (decided by ' + iv.decided_by + ')' }; }
    return resultParts(iv.status, iv.outcome);
  }

  // A /v1/me answer names a principal only when it has an id and a known role.
  function principal(body) {
    return !!body && typeof body.id === 'string' && body.id !== '' && (body.role === 'person' || body.role === 'agent');
  }

  function readOnly(role) { return role !== 'person'; }

  function shouldPoll(s) { return !!s.signedIn && !s.confirmOpen && !s.hidden; }

  function clock(d) {
    function two(n) { return (n < 10 ? '0' : '') + n; }
    return two(d.getHours()) + ':' + two(d.getMinutes()) + ':' + two(d.getSeconds());
  }

  var api = {
    STATUSES: STATUSES, DEFAULT_HISTORY: DEFAULT_HISTORY, POLL_MS: POLL_MS, meRequest: meRequest, pendingRequest: pendingRequest,
    reportsRequest: reportsRequest, historyRequest: historyRequest, getRequest: getRequest,
    decisionRequest: decisionRequest, ackRequest: ackRequest, noteError: noteError,
    resultLabel: resultLabel, resultParts: resultParts, stateParts: stateParts, statusWord: statusWord,
    badgeClass: badgeClass, ago: ago, expiresIn: expiresIn, emptyText: emptyText, errorLabel: errorLabel, pairs: pairs, formatArgs: formatArgs,
    items: items, oldestFirst: oldestFirst, newestFirst: newestFirst, LIST_CAP: LIST_CAP, capNotice: capNotice,
    settled: settled, claimed: claimed, stateLabel: stateLabel, principal: principal, readOnly: readOnly, shouldPoll: shouldPoll, clock: clock
  };

  if (typeof module !== 'undefined' && module.exports) { module.exports = api; } else { root.ConsoleLogic = api; }
}(this));
