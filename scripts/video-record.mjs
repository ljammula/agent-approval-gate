// Records one shot of the video from a headless Chrome over the DevTools Protocol, with no dependencies.
// Usage: node video-record.mjs <devtools-port> <shot> <context.json> <out-dir>
// shot is one of title, terminal, console (3a-3c), console2 (3d-3e), readonly, jaeger, pattern, a2a, brief, verdicts, report, closing. It captures 1280x720 jpeg
// frames with Page.startScreencast, draws each caption of docs/video-script.md as a fixed bar, and writes
// <out-dir>/<n>/concat.txt, an ffmpeg concat list whose durations come from when each frame arrived.
import { mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { loadShots, shotRows } from './video-shots.mjs';

const [port, shot, ctxPath, outRoot] = process.argv.slice(2);
if (!outRoot) {
  console.error('usage: video-record.mjs <devtools-port> <shot> <context.json> <out-dir>');
  process.exit(2);
}
const ctx = JSON.parse((await import('node:fs')).readFileSync(ctxPath, 'utf8'));
const NUMBER = { title: 1, terminal: 2, console: 3, console2: 3, readonly: 4, jaeger: 5, pattern: 6, a2a: 7, brief: 8, verdicts: 9, report: 10, closing: 11 };
const ROWS = { console: ['3a', '3b', '3c'], console2: ['3d', '3e'] };
const TIMEOUT_MS = 60000;
const rows = shotRows(loadShots(), NUMBER[shot]).filter((r) => !ROWS[shot] || ROWS[shot].includes(r.id));
if (!rows.length) { console.error('unknown shot ' + shot); process.exit(2); }
const dir = join(outRoot, shot);
mkdirSync(dir, { recursive: true });

let nextId = 1;
const pending = new Map();
const frames = [];
let ws;
let recording = false;

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const fail = (m) => { console.error('FAIL: ' + m); process.exit(1); };

const send = (method, params = {}) => new Promise((resolve, reject) => {
  const id = nextId++;
  pending.set(id, { resolve, reject });
  ws.send(JSON.stringify({ id, method, params }));
});

function onMessage(ev) {
  const msg = JSON.parse(ev.data);
  if (msg.id && pending.has(msg.id)) {
    const { resolve, reject } = pending.get(msg.id);
    pending.delete(msg.id);
    if (msg.error) { reject(new Error(msg.error.message)); } else { resolve(msg.result); }
  } else if (msg.method === 'Page.screencastFrame') {
    const at = performance.now();
    send('Page.screencastFrameAck', { sessionId: msg.params.sessionId }).catch(() => {});
    if (!recording) { return; }
    const file = join(dir, `f${String(frames.length + 1).padStart(6, '0')}.jpg`);
    writeFileSync(file, Buffer.from(msg.params.data, 'base64'));
    frames.push({ file, at });
  }
}

async function evaluate(expression) {
  const r = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true });
  if (r.exceptionDetails) { throw new Error('page error: ' + (r.exceptionDetails.exception?.description || r.exceptionDetails.text)); }
  return r.result.value;
}

async function waitFor(what, expression) {
  const deadline = Date.now() + TIMEOUT_MS;
  while (Date.now() < deadline) {
    if (await evaluate(`Boolean(${expression})`)) { return; }
    await sleep(100);
  }
  fail(`timed out after ${TIMEOUT_MS / 1000} s waiting for ${what}`);
}

async function goto(url) {
  await send('Page.navigate', { url });
  await sleep(300);
  await waitFor('the page to load', "document.readyState === 'complete'");
}

// caption draws the fixed bottom bar; the page gets bottom padding so the bar covers no content.
async function caption(text) {
  await evaluate(`(() => {
    let d = document.getElementById('aag-caption');
    if (!d) {
      d = document.createElement('div');
      d.id = 'aag-caption';
      d.style.cssText = 'position:fixed;left:0;right:0;bottom:0;z-index:2147483647;background:#0a0e18;color:#fff;border-top:4px solid #5aa2ff;font:600 31px/1.3 -apple-system,Helvetica,Arial,sans-serif;padding:16px 40px;text-align:center;box-sizing:border-box;min-height:112px;display:flex;align-items:center;justify-content:center';
      document.documentElement.appendChild(d);
    }
    d.textContent = ${JSON.stringify(text)};
    if (document.body) { document.body.style.paddingBottom = '140px'; }
  })()`);
}

const q = (sel) => `document.querySelector(${JSON.stringify(sel)})`;
const t = (name) => `[data-test="${name}"]`;
const cardWith = (needle) => `Array.from(document.querySelectorAll('[data-test="proposal"]')).find((c) => c.textContent.includes(${JSON.stringify(needle)}))`;
const inCard = (card, name) => `${card}.querySelector(${JSON.stringify(t(name))})`;

async function typeInto(selExpr, value, perCharMs = 45) {
  await evaluate(`${selExpr}.focus()`);
  for (let i = 1; i <= value.length; i++) {
    await evaluate(`(() => { const n = ${selExpr}; n.value = ${JSON.stringify(value.slice(0, i))}; n.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    await sleep(perCharMs);
  }
}

const scrollTo = (selExpr, block = 'start') => evaluate(`${selExpr}.scrollIntoView({ block: ${JSON.stringify(block)}, behavior: 'smooth' })`);

// step sets a row's caption, runs its action, then holds until the row's seconds have passed.
async function step(row, action) {
  const began = Date.now();
  await caption(row.caption);
  console.log(`   ${row.id}: ${row.caption}`);
  if (action) { await action(); }
  const left = row.seconds * 1000 - (Date.now() - began);
  if (left > 0) { await sleep(left); }
}

async function signIn(token, expected) {
  await waitFor('the console to load', q(t('signin')));
  await typeInto(q(t('token')), token, 12);
  await evaluate(`${q(t('signin'))}.click()`);
  await waitFor(`session "${expected}"`, `${q(t('session'))}.textContent === ${JSON.stringify(expected)}`);
}

const row = (id) => rows.find((r) => r.id === id) || rows[0];

const shots = {
  title: () => step(rows[0]),
  closing: () => step(rows[0]),
  terminal: () => step(rows[0], () => evaluate('window.__go()')),
  pattern: () => step(rows[0], () => evaluate('window.__go()')),
  a2a: () => step(rows[0], () => evaluate('window.__go()')),
  brief: () => step(rows[0], () => evaluate('window.__go()')),
  verdicts: () => step(rows[0]),

  async readonly() {
    await step(rows[0], async () => {
      await signIn(ctx.agentToken, 'signed in as ticket-triage (agent)');
      await waitFor('the pending card', `document.querySelectorAll('[data-test="proposal"]').length === 1`);
      await waitFor('the read-only banner', `!${q(t('readonly'))}.hidden`);
      if (await evaluate(`${q(t('approve'))} !== null || ${q(t('reject'))} !== null || ${q(t('ack'))} !== null`)) { fail('an agent token sees an action button'); }
    });
  },

  async console() {
    await step(row('3a'), () => signIn(ctx.personToken, 'signed in as support-1 (person)'));
    await step(row('3b'), async () => {
      await waitFor('the pending card', `document.querySelectorAll('[data-test="proposal"]').length === 1`);
      await scrollTo(cardWith(ctx.refundReason));
      await sleep(7000);
      await evaluate('window.scrollBy({ top: 260, behavior: "smooth" })');
    });
    await step(row('3c'), async () => {
      const card = cardWith(ctx.refundReason);
      await scrollTo(card);
      await sleep(600);
      await evaluate(`${inCard(card, 'approve')}.click()`);
      await waitFor('the approve step', inCard(card, 'step'));
      await typeInto(inCard(card, 'note'), 'damage confirmed in the photo');
      await evaluate(`${inCard(card, 'confirm')}.click()`);
      await waitFor('the executed result', `Array.from(document.querySelectorAll('[data-test="recent-item"]')).some((i) => i.textContent.includes('ticket t-2001') && i.textContent.endsWith(': executed'))`);
    });
  },

  async console2() {
    // A new page: the caption comes first, so the quick silent sign-in is under it.
    await caption(row('3d').caption);
    await signIn(ctx.personToken, 'signed in as support-1 (person)');
    await step(row('3d'), async () => {
      await waitFor('the second pending card', `document.querySelectorAll('[data-test="proposal"]').length === 1`);
      const card = cardWith(ctx.rejectReason);
      await scrollTo(card);
      await sleep(600);
      await evaluate(`${inCard(card, 'reject')}.click()`);
      await waitFor('the reject step', inCard(card, 'step'));
      await evaluate(`${inCard(card, 'confirm')}.click()`);
      await waitFor('the empty-note error', `${inCard(card, 'step-error')}.textContent !== ''`);
      await sleep(3500);
      await typeInto(inCard(card, 'note'), 'not covered by the refund policy');
      await evaluate(`${inCard(card, 'confirm')}.click()`);
      await waitFor('the rejected result', `Array.from(document.querySelectorAll('[data-test="recent-item"]')).some((i) => i.textContent.endsWith(': rejected'))`);
    });
    await step(row('3e'), async () => {
      const report = q(t('report'));
      await scrollTo(report);
      await sleep(1500);
      await evaluate(`${q(t('report') + ' ' + t('ack'))}.click()`);
      await waitFor('the ack step', q(t('report') + ' ' + t('step')));
      await typeInto(q(t('report') + ' ' + t('note')), 'seen, thanks');
      await evaluate(`${q(t('report') + ' ' + t('confirm'))}.click()`);
      await waitFor('the report acknowledged', `Array.from(document.querySelectorAll('[data-test="recent-item"]')).some((i) => i.textContent.includes('acknowledged by support-1'))`);
    });
  },

  async jaeger() {
    await step(row('5a'));
    await step(row('5b'), async () => {
      await goto(ctx.approveTraceUrl);
      await waitFor('the approval spans', "document.body.innerText.includes('gate.recheck') && document.body.innerText.includes('gate.execute')");
      await caption(row('5b').caption);
    });
  },

  async report() {
    await step(rows[0], async () => {
      await sleep(3000);
      const end = await evaluate('Math.max(0, document.documentElement.scrollHeight - window.innerHeight)');
      const ms = (rows[0].seconds - 8) * 1000;
      const began = Date.now();
      for (;;) {
        const f = Math.min(1, (Date.now() - began) / ms);
        await evaluate(`window.scrollTo(0, ${end} * ${f})`);
        if (f >= 1) { break; }
        await sleep(33);
      }
    });
  },
};

async function main() {
  const res = await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' });
  if (!res.ok) { fail(`opening a target: HTTP ${res.status}`); }
  const target = await res.json();
  ws = await new Promise((resolve, reject) => {
    const s = new WebSocket(target.webSocketDebuggerUrl);
    s.addEventListener('open', () => resolve(s));
    s.addEventListener('error', () => reject(new Error('DevTools WebSocket error')));
  });
  ws.addEventListener('message', onMessage);
  await send('Page.enable');
  await send('Runtime.enable');
  await send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 720, deviceScaleFactor: 1, mobile: false });
  const start = { title: ctx.pages.title, closing: ctx.pages.closing, terminal: ctx.pages.terminal, pattern: ctx.pages.pattern, a2a: ctx.pages.a2a, brief: ctx.pages.brief, verdicts: ctx.pages.verdicts, report: ctx.pages.report, console: ctx.base + '/console/', console2: ctx.base + '/console/', readonly: ctx.base + '/console/', jaeger: ctx.proposeTraceUrl }[shot];
  await goto(start);
  if (shot === 'jaeger') { await waitFor('the span names', "document.body.innerText.includes('gate.propose') && document.body.innerText.includes('invoke_agent')"); }
  await send('Page.startScreencast', { format: 'jpeg', quality: 85, maxWidth: 1280, maxHeight: 720, everyNthFrame: 1 });
  recording = true;
  await shots[shot]();
  const end = performance.now();
  recording = false;
  await send('Page.stopScreencast');
  if (frames.length === 0) { fail('no frames captured'); }
  const list = frames.map((f, i) => `file '${f.file}'\nduration ${(((i + 1 < frames.length ? frames[i + 1].at : end) - f.at) / 1000).toFixed(4)}`);
  writeFileSync(join(dir, 'concat.txt'), list.join('\n') + '\n');
  await fetch(`http://127.0.0.1:${port}/json/close/${target.id}`).catch(() => {});
  console.log(`shot ${shot}: ${frames.length} frames, ${((end - frames[0].at) / 1000).toFixed(1)} s`);
  process.exit(0);
}

main().catch((err) => fail(err.message));
