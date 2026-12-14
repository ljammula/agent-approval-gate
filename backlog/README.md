# Backlog

One markdown file per ticket: `T-<number>-<short-name>.md`, copied from `TEMPLATE.md`.

`status` moves `ready` → `in-review` (the workflow sets it on the PR branch) → `done` (you, when you merge).
Only `ready` tickets can be run. To see it on a GitHub Project board, open an issue for the ticket
and put `Closes #<issue>` in the ticket: the PR carries it, and the merge moves the card to Done.

Every ticket gets a plan before code (local runner). `plan: review` makes it wait for you in a
draft PR; `plan: skip` is for trivial changes. See the kit's `local/README.md`, "Plan before code".

- On this Mac: `<kit>/local/run.sh --agent codex <repo> backlog/T-001-example.md` (or `--agent claude`).
- On GitHub Actions: Actions → **Ticket to PR** → Run workflow → the ticket path, or
  `gh workflow run ticket.yml -f ticket=backlog/T-001-example.md -f agent=claude`.
