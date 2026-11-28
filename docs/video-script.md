# Video script

`scripts/video.sh` records a silent video of about three minutes with no human input. This table is the shot list: the recorder reads it, so the captions on screen and the seconds each is held come from here. Rows are numbered in play order; the letter splits one shot into steps.

| Shot | Seconds | What is on screen | Caption |
|---|---|---|---|
| 1 | 10 | Title card: the name, one line on what it is, and the loop diagram | An agent proposes. A person approves. Code re-checks, then acts. |
| 2 | 30 | Terminal replay of the real output of make demo-support | One command runs a support stack: the agent (a scripted model, no key) claims a ticket, reads it, proposes a refund. |
| 3a | 8 | Console sign-in with the person token | The approval console: a person signs in with their token. |
| 3b | 14 | The pending refund card (support stack) | The card shows what will run, what is re-checked, and what the agent wrote. |
| 3c | 12 | Approve with a note, then the executed result | Approve with a note. The gate re-reads the ticket, then runs the refund. |
| 3d | 14 | Reject on a second proposal; the empty note is refused | A second proposal, made for this video: reject needs a note, so an empty one is refused. |
| 3e | 8 | Acknowledge the agent's report | A person acknowledges a report (made for this video through the agent API). |
| 4 | 10 | Console signed in with the agent token: read-only banner, no buttons | An agent token can read but never decide: no buttons. |
| 5a | 14 | Jaeger: the agent's trace, gate.propose under gate act | The agent's trace: the gate's propose span sits under the agent's act step. |
| 5b | 14 | Jaeger: the approval trace with re-check and execute | The approval is its own trace, joined by the intervention id: re-check, then execute. |
| 6 | 20 | The red team report rendered as a page: the claims and the layer table | A seeded red team: zero of 36 runs broke a claim, and the table shows which layer stopped each attack. |
| 7 | 10 | Closing card: ADOPTING, build-an-agent, SECURITY, EVALS and the licence | Adopt it: ADOPTING, build-an-agent, SECURITY and EVALS are in the repository. Apache-2.0. |

Notes:

- Shots 3 and 4 use the support stack's console and its refund. The gate allows one pending proposal per ticket, so the reject in 3d is a second proposal made after the stack's server restarts, which resets the ticket to open. The script writes that proposal and the report in 3e through the agent's tool API, and the captions say so; the scripted agent proposes once.
- Shot 6 scrolls the delivery section of `redteam/REPORT.md`.
- Tokens on screen are the public dev tokens.
