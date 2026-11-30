// Drives the console in a headless Chrome over the DevTools Protocol, with no dependencies.
// Usage: node console-walk.mjs <base-url> <devtools-port> <person-token> <agent-token>
// It signs in as the agent (read-only), then as the person, and approves, rejects and acknowledges
// the seeded proposals and report through real DOM events. Exits non-zero on any failure.
const [base, port, personToken, agentToken] = process.argv.slice(2);
if (!agentToken) {
  console.error('usage: console-walk.mjs <base-url> <devtools-port> <person-token> <agent-token>');
  process.exit(2);
}

const TIMEOUT_MS = 30000;
const violations = [];
const dialogs = [];
let nextId = 1;
const pending = new Map();

function fail(message) {
  console.error('FAIL: ' + message);
  console.error('CSP violations: ' + JSON.stringify(violations));
  process.exit(1);
}

async function openTarget() {
  const res = await fetch(`http://127.0.0.1:${port}/json/new?${encodeURIComponent(base + '/console/')}`, { method: 'PUT' });
  if (!res.ok) { fail(`opening a target: HTTP ${res.status}`); }
  return res.json();
}

function connect(url) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(url);
    ws.addEventListener('open', () => resolve(ws));
    ws.addEventListener('error', () => reject(new Error('DevTools WebSocket error')));
  });
}

function isCspMessage(text) { return /content security policy/i.test(text || ''); }

function onEvent(msg) {
  const p = msg.params;
  if (msg.method === 'Log.entryAdded' && (p.entry.source === 'security' || isCspMessage(p.entry.text))) { violations.push(p.entry.text); }
  if (msg.method === 'Runtime.consoleAPICalled' && p.type === 'error' && p.args.some((a) => isCspMessage(a.value))) { violations.push('console error'); }
  if (msg.method === 'Runtime.exceptionThrown' && isCspMessage(JSON.stringify(p))) { violations.push('exception'); }
  if (msg.method === 'Page.javascriptDialogOpening') { dialogs.push(p.message); }
}

function listen(ws) {
  ws.addEventListener('message', (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.id && pending.has(msg.id)) {
      const { resolve, reject } = pending.get(msg.id);
      pending.delete(msg.id);
      if (msg.error) { reject(new Error(msg.error.message)); } else { resolve(msg.result); }
    } else if (msg.method) { onEvent(msg); }
  });
}

const send = (ws, method, params = {}) => new Promise((resolve, reject) => {
  const id = nextId++;
  pending.set(id, { resolve, reject });
  ws.send(JSON.stringify({ id, method, params }));
});

async function evaluate(ws, expression) {
  const r = await send(ws, 'Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) { throw new Error('page error: ' + (r.exceptionDetails.exception?.description || r.exceptionDetails.text)); }
  return r.result.value;
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

async function waitFor(ws, what, expression) {
  console.log('   waiting for ' + what);
  const deadline = Date.now() + TIMEOUT_MS;
  while (Date.now() < deadline) {
    if (await evaluate(ws, `Boolean(${expression})`)) { return; }
    await sleep(100);
  }
  fail(`timed out after ${TIMEOUT_MS / 1000} s waiting for ${what}`);
}

const q = (sel) => `document.querySelector(${JSON.stringify(sel)})`;
const t = (name) => `[data-test="${name}"]`;
const click = (ws, sel) => evaluate(ws, `${q(sel)}.click()`);
const text = (ws, sel) => evaluate(ws, `${q(sel)}.textContent`);

async function typeInto(ws, sel, value) {
  await evaluate(ws, `(() => { const n = ${q(sel)}; n.focus(); n.value = ${JSON.stringify(value)}; n.dispatchEvent(new Event('input', { bubbles: true })); })()`);
}

async function signIn(ws, token, expected) {
  await typeInto(ws, t('token'), token);
  await click(ws, t('signin'));
  await waitFor(ws, `session "${expected}"`, `${q(t('session'))}.textContent === ${JSON.stringify(expected)}`);
}

function check(cond, what) {
  if (!cond) { fail(what); }
  console.log('   ok: ' + what);
}

// cardWith selects the first card of a kind whose text contains needle.
const cardWith = (kind, needle) => `Array.from(document.querySelectorAll(${JSON.stringify(t(kind))})).find((c) => c.textContent.includes(${JSON.stringify(needle)}))`;

async function decide(ws, subject, action) {
  const card = cardWith('proposal', 'widget ' + subject);
  await evaluate(ws, `${card}.querySelector(${JSON.stringify(t(action))}).click()`);
  await waitFor(ws, `${action} step on ${subject}`, `${card}.querySelector(${JSON.stringify(t('step'))})`);
  return card;
}

async function confirmWith(ws, card, note) {
  await evaluate(ws, `(() => { const n = ${card}.querySelector('[data-test="note"]'); n.value = ${JSON.stringify(note)}; n.dispatchEvent(new Event('input', { bubbles: true })); ${card}.querySelector('[data-test="confirm"]').click(); })()`);
}

async function main() {
  const target = await openTarget();
  const ws = await connect(target.webSocketDebuggerUrl);
  listen(ws);
  for (const d of ['Runtime', 'Log', 'Page']) { await send(ws, d + '.enable'); }
  await waitFor(ws, 'the console to load', q(t('signin')));

  console.log('step 1: the agent token reads but cannot act');
  await signIn(ws, agentToken, 'signed in as a1 (agent)');
  await waitFor(ws, 'two pending cards', `document.querySelectorAll(${JSON.stringify(t('proposal'))}).length === 2`);
  check(await evaluate(ws, `!${q(t('readonly'))}.hidden`), 'the read-only banner shows');
  check(await evaluate(ws, `${q(t('approve'))} === null && ${q(t('reject'))} === null && ${q(t('ack'))} === null`), 'no action button exists');
  await click(ws, t('signout'));
  await waitFor(ws, 'the sign-in form after sign out', `!${q(t('signin-form'))}.hidden && ${q(t('pending-list'))}.children.length === 0`);

  console.log('step 2: the person token sees the work');
  await signIn(ws, personToken, 'signed in as p1 (person)');
  await waitFor(ws, 'two pending cards', `document.querySelectorAll(${JSON.stringify(t('proposal'))}).length === 2`);
  await waitFor(ws, 'one report', `document.querySelectorAll(${JSON.stringify(t('report'))}).length === 1`);
  check(await evaluate(ws, `!${q(t('readonly'))} || ${q(t('readonly'))}.hidden`), 'no read-only banner for a person');

  console.log('step 3: agent-written markup renders as text');
  const img = '<img src=x onerror=alert(1)>';
  check(await evaluate(ws, `(() => { const c = ${cardWith('proposal', img)}; return Boolean(c) && c.textContent.includes(${JSON.stringify(img)}) && c.querySelector('img') === null; })()`), 'the <img> reason is literal text with no img element');
  check(await evaluate(ws, `${q(t('history-status'))}.value === 'executed' && ${q(t('history-status'))}.options[0].textContent === 'pending approval'`), 'history opens on executed and names statuses in words');

  console.log('step 4: approve w1');
  let card = await decide(ws, 'w1', 'approve');
  await confirmWith(ws, card, 'ok from the browser');
  await waitFor(ws, 'w1 result "executed"', `Array.from(document.querySelectorAll(${JSON.stringify(t('recent-item'))})).some((i) => i.textContent.includes('widget w1') && i.textContent.endsWith(': executed'))`);
  check(await evaluate(ws, `(() => { const c = ${cardWith('proposal', 'widget w1')}; return Boolean(c) && c.classList.contains('decided') && c.querySelector(${JSON.stringify(t('approve'))}) === null && c.querySelector('.badge-good') !== null; })()`), 'the decided card shows its result in place, without buttons');
  check(await evaluate(ws, `${q(t('recent-item') + ' .badge-good')}.textContent === 'executed'`), 'the session list shows a green executed badge');

  console.log('step 5: reject w3 (an empty note is blocked first)');
  card = await decide(ws, 'w3', 'reject');
  await confirmWith(ws, card, '   ');
  await waitFor(ws, 'the empty-note error', `${card}.querySelector(${JSON.stringify(t('step-error'))}).textContent !== ''`);
  check(await evaluate(ws, `${card}.querySelector(${JSON.stringify(t('step'))}) !== null && ${q(t('recent-list'))}.children.length === 1`), 'the empty note was blocked in the page, nothing was sent');
  await confirmWith(ws, card, 'not now');
  await waitFor(ws, 'w3 result "rejected"', `Array.from(document.querySelectorAll(${JSON.stringify(t('recent-item'))})).some((i) => i.textContent.includes('widget w3') && i.textContent.endsWith(': rejected'))`);
  await evaluate(ws, `${q(t('refresh'))}.click()`);
  await waitFor(ws, 'the decided cards to leave on refresh', `${q(t('pending-list'))}.textContent === 'No proposals waiting for a person.'`);

  console.log('step 6: acknowledge the report');
  await evaluate(ws, `${q(t('report') + ' ' + t('ack'))}.click()`);
  await waitFor(ws, 'the ack step', q(t('report') + ' ' + t('step')));
  await evaluate(ws, `(() => { const c = ${q(t('report'))}; c.querySelector('[data-test="note"]').value = 'seen'; c.querySelector('[data-test="confirm"]').click(); })()`);
  await waitFor(ws, 'the report acknowledged', `Array.from(document.querySelectorAll(${JSON.stringify(t('recent-item'))})).some((i) => i.textContent.includes('acknowledged by p1'))`);

  console.log('step 7: no CSP violation and no dialog');
  check(violations.length === 0, 'zero CSP violations');
  check(dialogs.length === 0, 'zero dialogs');
  ws.close();
  console.log('console walk ok');
}

main().catch((err) => fail(err.message));
