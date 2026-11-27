// Takes a screenshot of a Jaeger trace page over the DevTools Protocol, with no dependencies.
// Usage: node trace-shot.mjs <trace-page-url> <devtools-port> <out.png>
// It waits until the span names have rendered, then writes a 1400x900 PNG.
import { writeFileSync } from 'node:fs';

const [url, port, out] = process.argv.slice(2);
if (!out) {
  console.error('usage: trace-shot.mjs <trace-page-url> <devtools-port> <out.png>');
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

async function main() {
  const res = await fetch(`http://127.0.0.1:${port}/json/new?${encodeURIComponent(url)}`, { method: 'PUT' });
  if (!res.ok) { throw new Error(`opening a target: HTTP ${res.status}`); }
  const ws = await connect((await res.json()).webSocketDebuggerUrl);
  await send(ws, 'Emulation.setDeviceMetricsOverride', { width: 1400, height: 900, deviceScaleFactor: 1, mobile: false });
  const deadline = Date.now() + TIMEOUT_MS;
  for (;;) {
    const r = await send(ws, 'Runtime.evaluate', {
      expression: "document.body.innerText.includes('gate.propose') && document.body.innerText.includes('invoke_agent')",
      returnByValue: true,
    });
    if (r.result.value) { break; }
    if (Date.now() > deadline) { throw new Error('timed out waiting for the span names'); }
    await sleep(200);
  }
  await sleep(500);
  const shot = await send(ws, 'Page.captureScreenshot', { format: 'png' });
  writeFileSync(out, Buffer.from(shot.data, 'base64'));
  ws.close();
  console.log('wrote ' + out);
}

main().catch((err) => { console.error('FAIL: ' + err.message); process.exit(1); });
