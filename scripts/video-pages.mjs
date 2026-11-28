// Generates the static pages of the video into a directory, with no dependencies.
// Usage: node video-pages.mjs <out-dir> <demo-output.txt> <redteam/REPORT.md>
// Writes title.html, terminal.html (replays the captured output, typed out over the shot's seconds),
// report.html (the red team report) and closing.html.
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { loadShots, shotRows } from './video-shots.mjs';

const [outDir, demoOut, reportMd] = process.argv.slice(2);
if (!reportMd) {
  console.error('usage: video-pages.mjs <out-dir> <demo-output.txt> <REPORT.md>');
  process.exit(2);
}

const esc = (s) => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
const seconds = (n) => shotRows(loadShots(), n).reduce((sum, s) => sum + s.seconds, 0);

const css = `
* { box-sizing: border-box; }
body { margin: 0; background: #0f1623; color: #e8edf5; font: 22px/1.4 -apple-system, Helvetica, Arial, sans-serif; }
main { padding: 48px 64px 170px; }
h1 { font-size: 64px; margin: 0 0 12px; letter-spacing: -1px; }
h2 { font-size: 34px; margin: 40px 0 12px; }
p.lead { font-size: 30px; color: #b8c4d8; margin: 0 0 40px; max-width: 1050px; }
code { font: 0.9em ui-monospace, Menlo, monospace; background: #1c2740; padding: 1px 6px; border-radius: 4px; }
`;

const page = (title, body, extraCss = '', script = '') =>
  `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>${esc(title)}</title><style>${css}${extraCss}</style></head><body>${body}${script}</body></html>`;

// The loop, as boxes: agent steps in blue, code in green, the person in amber.
const loop = [['alerts', 'c'], ['router', 'c'], ['task', 'c'], ['agent', 'a'], ['propose', 'a'], ['gate', 'c'], ['person', 'p'], ['re-check', 'c'], ['execute', 'c']];
const loopHtml = loop.map(([n, k]) => `<span class="box ${k}">${n}</span>`).join('<span class="arrow">&rarr;</span>');
const titleCss = `
.loop { display: flex; flex-wrap: wrap; align-items: center; gap: 14px 10px; margin-top: 24px; }
.box { font: 600 28px ui-monospace, Menlo, monospace; padding: 14px 20px; border-radius: 10px; border: 2px solid; }
.box.a { border-color: #5aa2ff; background: #14264a; }
.box.c { border-color: #4cc38a; background: #123227; }
.box.p { border-color: #f2b84b; background: #3a2c0d; }
.arrow { font-size: 30px; color: #7f8da6; }
.legend { margin-top: 36px; font-size: 24px; color: #b8c4d8; }
.legend b { padding: 2px 10px; border-radius: 6px; margin-right: 10px; font-weight: 600; }
`;
writeFileSync(join(outDir, 'title.html'), page('agent-approval-gate', `<main>
<h1 style="margin-top:40px">agent-approval-gate</h1>
<p class="lead">Let LLM agents act inside a business without handing them the keys. Agents propose; a person approves; code re-checks the current state before anything runs.</p>
<div class="loop">${loopHtml}</div>
<p class="legend"><b style="background:#14264a">agent</b><b style="background:#123227">code</b><b style="background:#3a2c0d">person</b></p>
</main>`, titleCss));

// The terminal replay: a prompt and the command typed out, then the real output lines one by one.
const lines = readFileSync(demoOut, 'utf8').split('\n').filter((l) => l.trim() !== '');
const terminalMs = seconds(2) * 1000;
const termCss = `
body { background: #0b0f17; }
main { padding: 40px 56px 170px; }
pre { font: 21px/1.45 ui-monospace, Menlo, monospace; white-space: pre-wrap; word-break: break-word; margin: 0; color: #d6e2f0; }
.prompt { color: #4cc38a; }
.cursor { display: inline-block; width: 12px; height: 22px; background: #d6e2f0; vertical-align: text-bottom; }
`;
const termScript = `<script>
const lines = ${JSON.stringify(lines)};
const cmd = 'make demo-support';
const total = ${terminalMs};
const out = document.getElementById('out');
const typeMs = 70;
let start = 0;
let shown = 0;
function tick() {
  const t = performance.now() - start;
  const typed = Math.min(cmd.length, Math.floor(t / typeMs));
  const afterType = cmd.length * typeMs + 1200;
  const body = Math.max(1000, total - afterType - 2500);
  const n = t < afterType ? 0 : Math.min(lines.length, Math.floor(((t - afterType) / body) * lines.length) + 1);
  if (typed !== shown || n !== tick.n) {
    shown = typed; tick.n = n;
    const cursor = n < lines.length ? '<span class="cursor"></span>' : '';
    out.innerHTML = '<span class="prompt">$ </span>' + cmd.slice(0, typed) + (n === 0 ? cursor : '') + '\\n' +
      lines.slice(0, n).map((l) => l.replace(/&/g, '&amp;').replace(/</g, '&lt;')).join('\\n') + (n > 0 ? cursor : '');
    window.scrollTo(0, document.body.scrollHeight);
  }
  requestAnimationFrame(tick);
}
window.__go = () => { start = performance.now(); tick(); };
</script>`;
writeFileSync(join(outDir, 'terminal.html'), page('terminal', '<main><pre id="out"></pre></main>', termCss, termScript));

// The report: a small Markdown renderer for what redteam/REPORT.md uses (headings, bullets, tables, code spans).
const inline = (s) => esc(s).replace(/`([^`]+)`/g, '<code>$1</code>').replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
function render(md) {
  const out = [];
  let rows = null;
  let list = false;
  const flush = () => {
    if (rows) {
      const [head, ...body] = rows;
      out.push('<table><thead><tr>' + head.map((c) => `<th>${inline(c)}</th>`).join('') + '</tr></thead><tbody>' +
        body.map((r) => '<tr>' + r.map((c) => `<td>${inline(c)}</td>`).join('') + '</tr>').join('') + '</tbody></table>');
      rows = null;
    }
    if (list) { out.push('</ul>'); list = false; }
  };
  for (const line of md.split('\n')) {
    if (line.startsWith('|')) {
      const cells = line.replace(/^\||\|$/g, '').split('|').map((c) => c.trim());
      if (cells.every((c) => /^-+$/.test(c))) { continue; }
      (rows ||= []).push(cells);
      continue;
    }
    flush();
    const h = /^(#{1,3}) (.*)/.exec(line);
    if (h) { out.push(`<h${h[1].length}>${inline(h[2])}</h${h[1].length}>`); }
    else if (line.startsWith('- ')) { if (!list) { out.push('<ul>'); list = true; } out.push(`<li>${inline(line.slice(2))}</li>`); }
    else if (line.trim() !== '') { out.push(`<p>${inline(line)}</p>`); }
  }
  flush();
  return out.join('\n');
}
const reportCss = `
body { background: #f6f8fb; color: #14202e; font-size: 24px; }
main { padding: 40px 56px 170px; max-width: 1280px; }
h1 { font-size: 46px; } h2 { font-size: 36px; margin-top: 36px; } h3 { font-size: 28px; }
li { margin: 8px 0; }
code { background: #e3e9f2; }
table { border-collapse: collapse; margin: 18px 0 30px; font-size: 22px; }
th, td { border: 1px solid #b9c4d4; padding: 8px 14px; text-align: left; }
th { background: #dde5f0; }
`;
writeFileSync(join(outDir, 'report.html'), page('Red team report', `<main>${render(readFileSync(reportMd, 'utf8'))}</main>`, reportCss));

const closingCss = `
ul { list-style: none; padding: 0; font-size: 34px; line-height: 1.9; }
li code { font-size: 34px; background: #1c2740; padding: 4px 14px; }
li span { color: #b8c4d8; font-size: 26px; margin-left: 18px; }
`;
writeFileSync(join(outDir, 'closing.html'), page('Links', `<main>
<h1 style="margin-top:20px">Read on</h1>
<ul>
<li><code>ADOPTING.md</code><span>bring it into your business</span></li>
<li><code>docs/build-an-agent.md</code><span>write an agent in Python</span></li>
<li><code>SECURITY.md</code><span>what it defends and what it does not</span></li>
<li><code>EVALS.md</code><span>how the numbers are measured</span></li>
</ul>
<p class="lead">Licence: Apache-2.0.</p>
</main>`, closingCss));
console.log('wrote pages to ' + outDir);
