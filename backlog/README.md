# Backlog

One markdown file per ticket: `T-<number>-<short-name>.md`, copied from `TEMPLATE.md`.

`status` moves `ready` → `in-review` (the workflow sets it on the PR branch) → `done` (you, when you merge).
Only `ready` tickets can be run. To run one: Actions → **Ticket to PR** → Run workflow → the ticket path.
Or from a terminal: `gh workflow run ticket.yml -f ticket=backlog/T-001-example.md -f agent=claude` (or `agent=codex`).
