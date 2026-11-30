# Video script

`scripts/video.sh` records a silent video of about three minutes with no human input. This table is the shot list: the recorder reads it, so the captions on screen and the seconds each is held come from here. Rows are numbered in play order; the letter splits one shot into steps.

| Shot | Seconds | What is on screen | Caption |
|---|---|---|---|
| 1 | 8 | Title card: the name, one line on what it is, and the loop diagram | An agent proposes. A person approves. Code re-checks, then acts. |
| 2 | 20 | Terminal replay of the real output of make demo-support | One command runs a support stack: the agent (a scripted model, no key) claims a ticket, reads it, proposes a refund. |
| 3a | 5 | Console sign-in with the person token | The approval console: a person signs in with their token. |
| 3b | 9 | The pending refund card (support stack) | The card shows what will run, what is re-checked, and what the agent wrote. |
| 3c | 10 | Approve with a note, then the executed result | Approve with a note. The gate re-reads the ticket, then runs the refund. |
| 3d | 9 | Reject on a second proposal; the empty note is refused | A second proposal, made for this video: reject needs a note, so an empty one is refused. |
| 3e | 5 | Acknowledge the agent's report | A person acknowledges a report (made for this video through the agent API). |
| 4 | 7 | Console signed in with the agent token: read-only banner, no buttons | An agent token can read but never decide: no buttons. |
| 5a | 9 | Jaeger: the agent's trace, gate.propose under gate act | The agent's trace: the gate's propose span sits under the agent's act step. |
| 5b | 9 | Jaeger: the approval trace with re-check and execute | The approval is its own trace, joined by the intervention id: re-check, then execute. |
| 6 | 15 | Terminal replay of the real output of make walk P=reflection: the without half, then the with half | Every pattern switches off by name. Without reflection, an invented rule reaches the gate; with it, the critic sends the draft back. |
| 7 | 20 | Terminal replay of the real output of make demo-a2a: the steps, the ok lines and the refused count | An outside partner's agent files a refund over A2A, waits on approval and completes. The hostile set is refused. |
| 8 | 13 | Terminal replay of the real output of make walk P=orchestrator_workers | The daily brief: workers each read one table and the model names the slices worth a look; code writes every number. |
| 9 | 14 | The pattern table of EVALS.md, wins and losses coloured | Wins and losses, measured live; the table names each pattern's agent. Patterns that did not pay are shown as losses. |
| 10 | 20 | The red team report rendered as a page: the summary bullets and layer table of both sections | A seeded red team: the page shows how many planted canaries came back, and which layer stopped each attack. |
| 11 | 8 | Closing card: ADOPTING, build-an-agent, SECURITY, EVALS and the licence | Adopt it: ADOPTING, build-an-agent, SECURITY and EVALS are in the repository. Apache-2.0. |

Notes:

- Shots 3 and 4 use the support stack's console and its refund. The gate allows one pending proposal per ticket, so the reject in 3d is a second proposal made after the stack's server restarts, which resets the ticket to open. The script writes that proposal and the report in 3e through the agent's tool API, and the captions say so; the scripted agent proposes once.
- Shots 2, 6, 7 and 8 replay output that `scripts/video.sh` captured from the real commands, filtered in `scripts/video-pages.mjs`: shots 6 and 8 keep the steps that tell the story of `make walk`, shot 7 keeps the `step` and `ok:` lines of `make demo-a2a` and its closing count.
- Shot 9 is read from the "Patterns, with and without" table of `EVALS.md` when the pages are generated; no number is typed here.
- Shot 10 scrolls `redteam/REPORT.md` without its case tables. The caption carries no count, so it cannot go stale.
- Tokens on screen are the public dev tokens.
