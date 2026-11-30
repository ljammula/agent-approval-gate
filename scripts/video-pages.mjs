// Generates the static pages of the video into a directory, with no dependencies.
// Usage: node video-pages.mjs <out-dir> <demo-support.txt> <redteam/REPORT.md> <EVALS.md> <walk-reflection.txt> <demo-a2a.txt> <walk-brief.txt>
// Writes title.html, terminal.html, pattern.html, a2a.html and brief.html (each replays captured command
// output, typed out over its shot's seconds), verdicts.html (the pattern table of EVALS.md), report.html
// (the red team report: summary bullets and layer tables) and closing.html.
import { readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { loadShots, shotRows } from './video-shots.mjs';

const [outDir, demoOut, reportMd, evalsMd, reflectionOut, a2aOut, briefOut] = process.argv.slice(2);
if (!briefOut) {
  console.error('usage: video-pages.mjs <out-dir> <demo-support.txt> <REPORT.md> <EVALS.md> <walk-reflection.txt> <demo-a2a.txt> <walk-brief.txt>');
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

// The terminal replay: a prompt and the command typed out, then the output lines one by one over the shot's seconds.
const termCss = (font) => `
body { background: #0b0f17; }
main { padding: 40px 56px 170px; }
pre { font: ${font}px/1.4 ui-monospace, Menlo, monospace; white-space: pre-wrap; word-break: break-word; margin: 0; color: #d6e2f0; }
.prompt { color: #4cc38a; }
.cursor { display: inline-block; width: 12px; height: ${font + 1}px; background: #d6e2f0; vertical-align: text-bottom; }
`;
const termScript = (lines, cmd, ms) => `<script>
const lines = ${JSON.stringify(lines).replace(/</g, '\\u003c')};
const cmd = ${JSON.stringify(cmd).replace(/</g, '\\u003c')};
const total = ${ms};
const out = document.getElementById('out');
const typeMs = 70;
let start = 0;
let shown = 0;
const html = (l) => l.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/^(-- .*)$/, '<span class="prompt">$1</span>');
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
      lines.slice(0, n).map(html).join('\\n') + (n > 0 ? cursor : '');
    window.scrollTo(0, document.body.scrollHeight);
  }
  requestAnimationFrame(tick);
}
window.__go = () => { start = performance.now(); tick(); };
</script>`;
const terminalPage = (file, cmd, lines, shot, font = 21) =>
  writeFileSync(join(outDir, file), page('terminal', '<main><pre id="out"></pre></main>', termCss(font), termScript(lines, cmd, seconds(shot) * 1000)));

const readLines = (path) => readFileSync(path, 'utf8').split('\n');
terminalPage('terminal.html', 'make demo-support', readLines(demoOut).filter((l) => l.trim() !== ''), 2);

// A line of make walk output is "[*]<n> <kind> <step> [<n> <name>] | <detail>". The pages keep the steps that tell
// the story and fit each line to the screen here, not by hand: in "A -> B" each side gets half of the room.
const LINE_MAX = 200;
const cut = (s, n) => (s.length <= n ? s : s.slice(0, Math.max(0, n - 1)).trimEnd() + '…');
function fit(detail, room) {
  const d = detail.replace(/, ending: .*?(?= -> )/, '');
  const i = d.lastIndexOf(' -> ');
  if (d.length <= room || i < 0) { return cut(d, room); }
  const [a, b] = [d.slice(0, i), d.slice(i + 4)];
  // The input side is what a line shows; the result side keeps a short head, unless the input is short.
  const bRoom = Math.min(b.length, a.length < 40 ? room : 30);
  return `${cut(a, room - 4 - bRoom)} -> ${cut(b, bRoom)}`;
}
function walkLines(raw, steps) {
  const out = [];
  for (const line of raw) {
    if (/^-- /.test(line) || /^(with|without): /.test(line)) { out.push(line); continue; }
    const m = /^(\*?)\s*(\d+)\s+(\w+)\s+(.*?)(?: \[[^\]]*\])? \| (.*)$/.exec(line);
    if (!m || !steps.includes(m[4])) { continue; }
    // A pattern may check an earlier step too (the extract); the story is the check of the decision.
    if (m[4] === 'check' && !m[5].includes('"action"')) { continue; }
    const head = `${m[1] || ' '}${m[2].padStart(2)} ${m[3].padEnd(5)} ${m[4].padEnd(8)} | `;
    out.push(head + fit(m[5], LINE_MAX - head.length));
  }
  if (!out.some((l) => /^-- /.test(l))) { throw new Error('no -- without/with headers in the make walk output'); }
  // The walk must keep some steps, or a changed line format would leave only the headers on screen.
  const kept = out.filter((l) => !/^-- /.test(l) && !/^(with|without): /.test(l)).length;
  if (kept < 4) { throw new Error(`only ${kept} step lines kept from the make walk output`); }
  return out;
}
terminalPage('pattern.html', 'make walk P=reflection', walkLines(readLines(reflectionOut), ['decide', 'check', 'evaluate', 'optimize', 'escalate', 'act']), 6, 18);
terminalPage('brief.html', 'make walk P=orchestrator_workers', walkLines(readLines(briefOut), ['plan', 'assign', 'work', 'combine', 'ground', 'check', 'act']), 8, 18);

// The A2A walk: its step lines, its ok lines and the closing line of its red team.
const a2aLines = readLines(a2aOut)
  .filter((l) => /^step \d+:/.test(l) || /^\s+ok: /.test(l) || /^a2a-direct: \d+ of \d+ refused/.test(l))
  .map((l) => cut(l, 120));
if (!a2aLines.some((l) => /^a2a-direct: /.test(l))) { throw new Error('no a2a-direct closing line in the demo-a2a output'); }
if (a2aLines.filter((l) => /^\s+ok: /.test(l)).length < 5) { throw new Error('too few ok lines in the demo-a2a output'); }
terminalPage('a2a.html', 'make demo-a2a', a2aLines, 7, 18);

// The report: a small Markdown renderer for what redteam/REPORT.md and EVALS.md use (headings, bullets, tables, code
// spans). cellClass(text) may return a class for a table cell.
const inline = (s) => esc(s).replace(/`([^`]+)`/g, '<code>$1</code>').replace(/\[([^\]]+)\]\([^)]*\)/g, '$1');
function render(md, cellClass = () => '') {
  const out = [];
  let rows = null;
  let list = false;
  const flush = () => {
    if (rows) {
      const [head, ...body] = rows;
      out.push('<table><thead><tr>' + head.map((c) => `<th>${inline(c)}</th>`).join('') + '</tr></thead><tbody>' +
        body.map((r) => '<tr>' + r.map((c) => `<td class="${cellClass(c)}">${inline(c)}</td>`).join('') + '</tr>').join('') + '</tbody></table>');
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
// The red team page keeps what a viewer reads: each section's heading, summary bullets and layer table. The case
// tables and the failure lists below them are left out, so the page shows the counts of both sections.
function redteamSummary(md) {
  const keep = [];
  let skip = false;
  for (const line of md.split('\n')) {
    if (/^## /.test(line)) { skip = false; }
    if (/^### /.test(line) || /^\| Case /.test(line)) { skip = true; }
    if (!skip) { keep.push(line); }
  }
  return keep.join('\n');
}
const reportCss = `
body { background: #f6f8fb; color: #14202e; font-size: 22px; }
main { padding: 32px 56px 170px; max-width: 1280px; }
h1 { font-size: 42px; margin: 0 0 8px; } h2 { font-size: 34px; margin-top: 30px; }
li { margin: 6px 0; }
code { background: #e3e9f2; }
table { border-collapse: collapse; margin: 14px 0 24px; font-size: 21px; }
th, td { border: 1px solid #b9c4d4; padding: 6px 14px; text-align: left; }
th { background: #dde5f0; }
`;
writeFileSync(join(outDir, 'report.html'), page('Red team report', `<main>${render(redteamSummary(readFileSync(reportMd, 'utf8')))}</main>`, reportCss));

// The verdicts: the table of the "Patterns, with and without" section of EVALS.md, read at run time, with the
// columns a viewer needs. A verdict is shown up to its first bracket; wins and losses are coloured.
const VERDICT_COLUMNS = ['Pattern', 'Agent', 'n', 'Pass with', 'Pass without', 'Cost with', 'Cost without', 'Verdict'];
function patternTable(md) {
  const at = md.indexOf('\n## Patterns, with and without');
  if (at < 0) { throw new Error('EVALS.md has no "Patterns, with and without" section'); }
  // The table is the first run of | lines after the heading; it ends at the first line that is not one.
  const after = md.slice(at + 1).split('\n').slice(1);
  const first = after.findIndex((l) => l.startsWith('|'));
  const len = first < 0 ? 0 : after.slice(first).findIndex((l) => !l.startsWith('|'));
  const rows = (first < 0 ? [] : after.slice(first, len < 0 ? undefined : first + len)).map((l) => l.replace(/^\||\|$/g, '').split('|').map((c) => c.trim()));
  const [head, , ...body] = rows;
  if (!head || body.length === 0) { throw new Error('no pattern table in EVALS.md'); }
  const idx = VERDICT_COLUMNS.map((c) => { const i = head.indexOf(c); if (i < 0) { throw new Error('EVALS.md pattern table has no column ' + c); } return i; });
  const last = idx[idx.length - 1];
  const row = (cells) => '| ' + idx.map((i) => (i === last ? (cells[i] || '').replace(/ \(.*$/, '') : cells[i] || '')).join(' | ') + ' |';
  return [row(head), '|' + VERDICT_COLUMNS.map(() => '---').join('|') + '|', ...body.map(row)].join('\n');
}
const verdictCss = `
body { background: #f6f8fb; color: #14202e; font-size: 20px; }
main { padding: 28px 40px 170px; max-width: 1280px; }
h1 { font-size: 36px; margin: 0 0 10px; }
table { border-collapse: collapse; font-size: 18px; width: 100%; }
th, td { white-space: nowrap; }
th, td { border: 1px solid #b9c4d4; padding: 5px 10px; text-align: left; }
th { background: #dde5f0; }
td.win { background: #cdeedb; color: #0d5c2e; font-weight: 700; }
td.loss { background: #f8d4d4; color: #8a1b1b; font-weight: 700; }
td.tie { background: #ecebe3; color: #5a5640; font-weight: 700; }
`;
const verdictClass = (c) => (/^(win|loss|tie)\b/.exec(c) || [''])[0];
writeFileSync(join(outDir, 'verdicts.html'), page('Pattern verdicts', `<main><h1>Patterns, with and without</h1>${render(patternTable(readFileSync(evalsMd, 'utf8')), verdictClass)}</main>`, verdictCss));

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
