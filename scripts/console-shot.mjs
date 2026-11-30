// Screenshots the console after two partner refunds on one order, over the DevTools Protocol, with no
// dependencies. Usage: node console-shot.mjs <base-url> <devtools-port> <person-token> <ticket-1> <ticket-2> <out.png>
// It signs in as the person, approves ticket 1 (executed) and ticket 2 (refused: the order changed
// after the proposal), then writes a 1280-wide PNG from the refused card to the end of the session list.
import { writeFileSync } from 'node:fs';

const [base, port, token, first, second, out] = process.argv.slice(2);
if (!out) {
  console.error('usage: console-shot.mjs <base-url> <devtools-port> <person-token> <ticket-1> <ticket-2> <out.png>');
  process.exit(2);
}

const TIMEOUT_MS = 30000;
let nextId = 1;
const pending = new Map();
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function connect(wsUrl) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(wsUrl);
    ws.addEventListener('open', () => resolve(ws));
    ws.addEventListener('error', () => reject(new Error('DevTools WebSocket error')));
    ws.addEventListener('message', (ev) => {
      const msg = JSON.parse(ev.data);
      if (msg.id && pending.has(msg.id)) {
        const { resolve: ok, reject: bad } = pending.get(msg.id);
        pending.delete(msg.id);
        if (msg.error) { bad(new Error(msg.error.message)); } else { ok(msg.result); }
      }
    });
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

async function waitFor(ws, what, expression) {
  const deadline = Date.now() + TIMEOUT_MS;
  while (Date.now() < deadline) {
    if (await evaluate(ws, `Boolean(${expression})`)) { return; }
    await sleep(100);
  }
  throw new Error(`timed out waiting for ${what}`);
}

const card = (ticket) => `Array.from(document.querySelectorAll('[data-test="proposal"]')).find((c) => c.querySelector('h3').textContent.endsWith(${JSON.stringify('ticket ' + ticket)}))`;

async function approve(ws, ticket, expected) {
  await waitFor(ws, `the card for ${ticket}`, card(ticket));
  await evaluate(ws, `${card(ticket)}.querySelector('[data-test="approve"]').click()`);
  await waitFor(ws, 'the confirm step', `${card(ticket)}.querySelector('[data-test="confirm"]')`);
  await evaluate(ws, `(() => { const c = ${card(ticket)}; c.querySelector('[data-test="note"]').value = 'approved'; c.querySelector('[data-test="confirm"]').click(); })()`);
  await waitFor(ws, `${ticket} ${expected}`, `Array.from(document.querySelectorAll('[data-test="recent-item"]')).some((i) => i.textContent.includes(${JSON.stringify('ticket ' + ticket)}) && i.querySelector('.badge').textContent === ${JSON.stringify(expected)})`);
}

async function main() {
  const res = await fetch(`http://127.0.0.1:${port}/json/new?${encodeURIComponent(base + '/console/')}`, { method: 'PUT' });
  if (!res.ok) { throw new Error(`opening a target: HTTP ${res.status}`); }
  const ws = await connect((await res.json()).webSocketDebuggerUrl);
  await send(ws, 'Emulation.setDeviceMetricsOverride', { width: 1280, height: 900, deviceScaleFactor: 1, mobile: false });
  await waitFor(ws, 'the sign-in form', `document.querySelector('[data-test="signin"]')`);
  await evaluate(ws, `(() => { const n = document.querySelector('[data-test="token"]'); n.value = ${JSON.stringify(token)}; document.querySelector('[data-test="signin"]').click(); })()`);
  await waitFor(ws, 'three pending cards', `document.querySelectorAll('[data-test="proposal"]').length === 3`);
  await approve(ws, first, 'executed');
  await approve(ws, second, 'refused');
  const height = await evaluate(ws, 'Math.ceil(document.documentElement.scrollHeight)');
  await send(ws, 'Emulation.setDeviceMetricsOverride', { width: 1280, height, deviceScaleFactor: 1, mobile: false });
  await sleep(500);
  // The clip runs from the refused card to the end of the session list, so the README image shows the
  // refusal and both results without the cards above it.
  const clip = await evaluate(ws, `(() => {
    const top = ${card(second)}.getBoundingClientRect().top + window.scrollY;
    const bottom = document.querySelector('[data-test="recent-list"]').getBoundingClientRect().bottom + window.scrollY;
    return { x: 0, y: Math.max(0, top - 6), width: 1280, height: Math.ceil(bottom - top + 18), scale: 1 };
  })()`);
  const shot = await send(ws, 'Page.captureScreenshot', { format: 'png', clip });
  writeFileSync(out, Buffer.from(shot.data, 'base64'));
  ws.close();
  console.log('wrote ' + out);
}

main().catch((err) => { console.error('FAIL: ' + err.message); process.exit(1); });
